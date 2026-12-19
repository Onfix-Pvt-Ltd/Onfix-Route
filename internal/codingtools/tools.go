// Package codingtools opens the user's locally installed coding assistants.
package codingtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Tool struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	State     string `json:"state"`
	Billing   string `json:"billing"`
	CanLaunch bool   `json:"can_launch"`
}

type command struct {
	path   string
	prefix []string
}

func (c command) args(args []string) []string {
	return append(append([]string(nil), c.prefix...), args...)
}

// Exclude both relative search roots and entries inside the gateway or target
// project, even when PATH lists those entries by their absolute paths.
func inside(path, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

type excluded struct {
	cwd, project    string
	cwdIsHomeOrRoot bool
}

func (e excluded) contains(path string) bool {
	if inside(path, e.project) {
		return true
	}
	if e.cwdIsHomeOrRoot {
		// PATH often includes ~/.local/bin or a per-user npm installation.
		rel, err := filepath.Rel(e.cwd, path)
		return err == nil && rel == "."
	}
	return inside(path, e.cwd)
}

func safeDirs(searchPath string, exclude excluded) []string {
	var dirs []string
	for _, dir := range filepath.SplitList(searchPath) {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir, err := canonical(dir)
		if err == nil && !exclude.contains(dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func executable(path string, exclude excluded) string {
	path, err := canonical(path)
	if err != nil || exclude.contains(path) || exclude.contains(filepath.Dir(path)) {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0111 == 0 {
		return ""
	}
	return path
}

func resolve(name, project string) command {
	cwd, err := os.Getwd()
	if err != nil {
		return command{}
	}
	cwd, err = canonical(cwd)
	if err != nil {
		return command{}
	}
	home, _ := os.UserHomeDir()
	home, _ = canonical(home)
	rel, err := filepath.Rel(cwd, home)
	exclude := excluded{cwd: cwd, project: project, cwdIsHomeOrRoot: (err == nil && rel == ".") || filepath.Dir(cwd) == cwd}
	dirs := safeDirs(os.Getenv("PATH"), exclude)
	for _, dir := range dirs {
		file := name
		if runtime.GOOS == "windows" {
			file += ".exe"
		}
		if path := executable(filepath.Join(dir, file), exclude); path != "" {
			return command{path: path}
		}
		if runtime.GOOS != "windows" || (name != "claude" && name != "codex") {
			continue
		}
		// On Windows npm usually puts only .cmd/.ps1 shims on PATH.
		// Invoke the package's own entry point with node, without a shell.
		entry := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
		if name == "claude" {
			entry = filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
		}
		if entry = executable(entry, exclude); entry != "" {
			for _, nodeDir := range dirs {
				if node := executable(filepath.Join(nodeDir, "node.exe"), exclude); node != "" {
					return command{path: node, prefix: []string{entry}}
				}
			}
		}
	}
	if name == "codex" {
		if path := desktopCodex(exclude); path != "" {
			return command{path: path}
		}
	}
	return command{}
}

// Use the same account environment for the status probe and interactive CLI.
// Leave managed settings and network policy in place. The official CLI
// resolves saved credentials and any billing overrides in its own settings.
func accountEnv(source []string) []string {
	var env []string
	for _, pair := range source {
		k, _, _ := strings.Cut(pair, "=")
		k = strings.ToUpper(k)
		if strings.HasPrefix(k, "LLMR_") || strings.HasPrefix(k, "ANTHROPIC_") || strings.HasPrefix(k, "OPENAI_") || strings.HasSuffix(k, "_API_KEY") {
			continue
		}
		switch k {
		case "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK", "GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_OAUTH_ACCESS_TOKEN", "AZURE_OPENAI_AD_TOKEN", "AZURE_CLIENT_SECRET", "HF_TOKEN", "HUGGING_FACE_HUB_TOKEN",
			"CODEX_HOME", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
			"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_SUBAGENT_MODEL", "CLAUDECODE", "NODE_OPTIONS", "NODE_PATH":
			continue
		}
		env = append(env, pair)
	}
	return env
}

type capture struct {
	buf      bytes.Buffer
	tooLarge bool
}

func (c *capture) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 16384 - c.buf.Len(); n > remaining {
		c.tooLarge = true
		p = p[:remaining]
	}
	_, _ = c.buf.Write(p)
	return n, nil
}

var probeSlots = make(chan struct{}, 2)

func probe(ctx context.Context, name string, c command, dir string) (string, string) {
	select {
	case probeSlots <- struct{}{}:
		defer func() { <-probeSlots }()
	case <-ctx.Done():
		return "unknown", "Check in CLI"
	}
	args := []string{"login", "status"}
	if name == "claude" {
		args = []string{"auth", "status", "--json"}
	}
	out, diagnostic, success := inspectCLI(ctx, c, args, dir, accountEnv(os.Environ()))
	return parse(name, out, diagnostic, success)
}

func inspectCLI(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
	cmd := exec.CommandContext(ctx, c.path, c.args(args)...)
	cmd.Dir, cmd.Env = dir, env
	hideProbe(cmd)
	cmd.WaitDelay = 250 * time.Millisecond
	var out, diagnostic capture
	cmd.Stdout, cmd.Stderr = &out, &diagnostic
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || out.tooLarge || diagnostic.tooLarge || (err != nil && !errors.As(err, &exit)) {
		return "", "", false
	}
	return out.buf.String(), diagnostic.buf.String(), err == nil
}

func parse(name, out, diagnostic string, success bool) (string, string) {
	const unknown = "Check in CLI"
	if name == "claude" {
		var s struct {
			LoggedIn                                                *bool
			AuthMethod, APIKeySource, APIProvider, SubscriptionType string
		}
		if json.Unmarshal([]byte(out), &s) != nil || s.LoggedIn == nil {
			return "unknown", unknown
		}
		if !*s.LoggedIn {
			return "signed_out", unknown
		}
		if !success {
			return "unknown", unknown
		}
		if s.APIKeySource != "" && !strings.EqualFold(s.APIKeySource, "none") {
			return "signed_in", "API key"
		}
		if s.APIProvider != "" && !strings.EqualFold(s.APIProvider, "firstParty") {
			return "signed_in", unknown
		}
		switch strings.ToLower(s.AuthMethod) {
		case "api_key", "api-key", "apikey":
			return "signed_in", "API key"
		case "claude.ai", "oauth":
			switch strings.ToLower(s.SubscriptionType) {
			case "pro":
				return "signed_in", "Claude Pro"
			case "max":
				return "signed_in", "Claude Max"
			case "ultra":
				return "signed_in", "Claude Ultra"
			case "team":
				return "signed_in", "Claude Team"
			case "enterprise":
				return "signed_in", "Claude Enterprise"
			}
			return "signed_in", "Claude account"
		}
		return "signed_in", unknown
	}
	for _, message := range []string{out, diagnostic} {
		// Codex can write startup warnings and the final status to stderr.
		// Only classify the last line, never return diagnostic text.
		line := strings.TrimSpace(message)
		line = strings.ToLower(strings.TrimSpace(line[strings.LastIndexByte(line, '\n')+1:]))
		switch {
		case line == "not logged in":
			return "signed_out", unknown
		case success && line == "logged in using chatgpt":
			return "signed_in", "ChatGPT"
		case success && (line == "logged in using an api key" || strings.HasPrefix(line, "logged in using an api key - ")):
			return "signed_in", "API key"
		}
	}
	return "unknown", unknown
}

func Status(ctx context.Context) []Tool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	home, _ := os.UserHomeDir()
	return statuses(ctx, home, resolve, probe)
}

func statuses(ctx context.Context, home string, lookup func(string, string) command, inspect func(context.Context, string, command, string) (string, string)) []Tool {
	tools := []Tool{{Name: "claude"}, {Name: "codex"}}
	var wg sync.WaitGroup
	for i := range tools {
		wg.Add(1)
		go func(t *Tool) {
			defer wg.Done()
			t.State, t.Billing = "missing", "Check in CLI"
			c := lookup(t.Name, "")
			if c.path == "" {
				return
			}
			t.Installed, t.CanLaunch = true, runtime.GOOS == "windows"
			t.State = "unknown"
			if filepath.IsAbs(home) {
				t.State, t.Billing = inspect(ctx, t.Name, c, home)
			}
		}(&tools[i])
	}
	wg.Wait()
	return tools
}

func Login(name string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return errors.New("user home unavailable")
	}
	return start(name, home, true, resolve, interactive)
}

func Launch(name, projectDir string) error {
	return start(name, projectDir, false, resolve, interactive)
}

func start(name, dir string, login bool, lookup func(string, string) command, open func(command, []string, string, []string) error) error {
	if name != "claude" && name != "codex" {
		return errors.New("unsupported coding tool")
	}
	if !filepath.IsAbs(dir) {
		return errors.New("choose an absolute project directory")
	}
	dir, err := canonical(dir)
	if err != nil {
		return errors.New("directory unavailable")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("directory unavailable")
	}
	project := dir
	var args []string
	if login {
		project = ""
		args = []string{"login"}
		if name == "claude" {
			args = []string{"auth", "login"}
		}
	}
	c := lookup(name, project)
	if c.path == "" {
		return errors.New("install the coding tool, add its installation directory to PATH, and restart LLMR")
	}
	return open(c, args, dir, accountEnv(os.Environ()))
}
