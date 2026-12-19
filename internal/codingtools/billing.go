package codingtools

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"llmr.local/internal/strictjson"
)

const (
	configLimit   = 512 * 1024
	checkSettings = "Check that your coding tool settings are readable regular files with supported syntax."
	checkClaude   = "Review Claude settings and remove custom authentication or provider overrides before starting a paired session."
	checkCodex    = "Review Codex settings and select the default OpenAI provider and ChatGPT login before starting a paired session."
)

func pairEnv(source []string) []string {
	env := accountEnv(source)
	kept := env[:0]
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && !pairOverride(strings.ToUpper(key)) {
			kept = append(kept, entry)
		}
	}
	return kept
}

func pairOverride(key string) bool {
	for _, prefix := range []string{"CODEX_", "CHATGPT_", "CLAUDE_", "CLAUDECODE", "ANTHROPIC_", "OPENAI_", "AZURE_", "AWS_", "GOOGLE_", "CLOUD_ML_", "NODE_", "LLMR_"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	switch key {
	case "SHELL", "ELECTRON_RUN_AS_NODE", "BASH_ENV", "ENV", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES":
		return true
	}
	return strings.HasSuffix(key, "_API_KEY") || strings.HasSuffix(key, "_AUTH_TOKEN") || strings.HasSuffix(key, "_ACCESS_TOKEN")
}

func billingBlock(home, project string) string {
	for _, dir := range []string{home, project} {
		if !filepath.IsAbs(dir) {
			return checkSettings
		}
		info, err := settingsInfo(filepath.Clean(dir))
		if err != nil || !info.IsDir() {
			return checkSettings
		}
		for _, file := range []string{"settings.json", "settings.local.json"} {
			if reason := inspectSettings(dir, ".claude", file, claudeBilling); reason != "" {
				return reason
			}
		}
		if reason := inspectSettings(dir, ".codex", "config.toml", codexBilling); reason != "" {
			return reason
		}
	}
	// Codex can also load a trusted repository's config when opened below its root.
	for dir := filepath.Dir(project); dir != project; dir = filepath.Dir(dir) {
		if dir != home {
			if reason := inspectSettings(dir, ".codex", "config.toml", codexBilling); reason != "" {
				return reason
			}
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	if runtime.GOOS == "windows" {
		for _, variable := range []string{"ProgramW6432", "ProgramFiles", "ProgramData"} {
			dir := os.Getenv(variable)
			if dir == "" {
				continue
			}
			if !filepath.IsAbs(dir) {
				return checkSettings
			}
			if reason := inspectSettings(dir, "ClaudeCode", "managed-settings.json", claudeBilling); reason != "" {
				return reason
			}
			if reason := inspectManagedDir(dir); reason != "" {
				return reason
			}
		}
	}
	return ""
}

// Inspect only named configuration files. Refuse links in the path and verify
// the opened object before reading even one byte from it.
func settingsInfo(path string) (os.FileInfo, error) {
	var chain []string
	for p := path; ; p = filepath.Dir(p) {
		chain = append(chain, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	var info os.FileInfo
	for i := len(chain) - 1; i >= 0; i-- {
		var err error
		info, err = os.Lstat(chain[i])
		if err != nil {
			return nil, err
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || (i > 0 && !info.IsDir()) {
			return nil, errors.New(checkSettings)
		}
	}
	return info, nil
}

func inspectSettings(root, subdir, file string, inspect func([]byte) string) string {
	path := filepath.Join(root, subdir, file)
	info, err := settingsInfo(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		return checkSettings
	}
	if !info.Mode().IsRegular() || info.Size() > configLimit {
		return checkSettings
	}
	f, err := os.Open(path)
	if err != nil {
		return checkSettings
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return checkSettings
	}
	b, err := io.ReadAll(io.LimitReader(f, configLimit+1))
	if err != nil || len(b) > configLimit || !utf8.Valid(b) {
		return checkSettings
	}
	return inspect(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}))
}

func inspectManagedDir(root string) string {
	dir := filepath.Join("ClaudeCode", "managed-settings.d")
	path := filepath.Join(root, dir)
	info, err := settingsInfo(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil || !info.IsDir() {
		return checkSettings
	}
	f, err := os.Open(path)
	if err != nil {
		return checkSettings
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return checkSettings
	}
	entries, err := f.ReadDir(65)
	if (err != nil && !errors.Is(err, io.EOF)) || len(entries) > 64 {
		return checkSettings
	}
	for _, entry := range entries {
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".json") && !strings.HasPrefix(entry.Name(), ".") {
			if reason := inspectSettings(root, dir, entry.Name(), claudeBilling); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func claudeBilling(b []byte) string {
	var settings map[string]json.RawMessage
	if err := strictjson.Decode(b, &settings); err != nil || settings == nil {
		return checkSettings
	}
	for key, raw := range settings {
		switch strings.ToLower(key) {
		case "apikeyhelper", "awscredentialexport", "awsauthrefresh", "gcpauthrefresh", "otelheadershelper":
			return checkClaude
		case "forceloginmethod":
			var method string
			if json.Unmarshal(raw, &method) != nil || method != "claudeai" {
				return checkClaude
			}
		case "env":
			var env map[string]string
			if json.Unmarshal(raw, &env) != nil || env == nil {
				return checkSettings
			}
			for k := range env {
				key := strings.ToUpper(k)
				if pairOverride(key) || key == "PATH" || key == "HOME" || key == "USERPROFILE" {
					return checkClaude
				}
			}
		}
	}
	return ""
}

// --ignore-user-config also drops the Windows sandbox implementation.
// Restore only the user's existing backend selection. A project cannot
// select a backend, change the permission scope or inject other flags.
func codexSandboxArgs(home string) ([]string, string) {
	var args []string
	reason := inspectSettings(home, ".codex", "config.toml", func(b []byte) string {
		var cfg struct {
			Windows struct {
				Sandbox *string `toml:"sandbox"`
			} `toml:"windows"`
			Features struct {
				PreferMXC *bool `toml:"prefer_mxc"`
			} `toml:"features"`
		}
		if toml.Unmarshal(b, &cfg) != nil {
			return checkSettings
		}
		if mode := cfg.Windows.Sandbox; mode != nil {
			switch *mode {
			case "mxc", "elevated", "unelevated":
				args = append(args, "-c", `windows.sandbox="`+*mode+`"`)
			default:
				return "Check the Windows sandbox selection in Codex settings."
			}
		}
		if prefer := cfg.Features.PreferMXC; prefer != nil {
			if *prefer {
				args = append(args, "-c", "features.prefer_mxc=true")
			} else {
				args = append(args, "-c", "features.prefer_mxc=false")
			}
		}
		return ""
	})
	return args, reason
}

// Named providers and profiles may coexist with ChatGPT. Check the
// defaults this session would select, including dotted and quoted keys.
func codexBilling(b []byte) string {
	var config map[string]any
	if toml.Unmarshal(b, &config) != nil {
		return checkSettings
	}
	for key, value := range config {
		switch key {
		case "model_provider":
			if value != "openai" {
				return checkCodex
			}
		case "forced_login_method":
			if value != "chatgpt" {
				return checkCodex
			}
		case "profile", "openai_base_url", "chatgpt_base_url", "chatgpt_auth_tokens", "api_key", "openai_api_key", "base_url", "env_key", "experimental_bearer_token", "auth", "auth_command", "auth_mode", "credential_store", "credentials", "preferred_auth_method":
			return checkCodex
		case "model_providers":
			providers, ok := value.(map[string]any)
			if !ok || providers["openai"] != nil {
				return checkCodex
			}
		}
	}
	return ""
}
