package codingtools

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoopCodexWindowsSandbox(t *testing.T) {
	p := pairFixture(t)
	for _, dir := range []string{p.home, p.project} {
		if err := os.Mkdir(filepath.Join(dir, ".codex"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(root, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, ".codex", "config.toml"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(p.project, "windows.sandbox='unelevated'")
	if args, why := codexSandboxArgs(p.home); why != "" || len(args) != 0 {
		t.Fatal("unexpected implicit backend", args, why)
	}
	for _, mode := range []string{"elevated", "unelevated", "mxc"} {
		write(p.home, "features.prefer_mxc=true\nsandbox_mode='danger-full-access'\n[windows]\nsandbox='"+mode+"'\n[profiles.ignore]\nmodel_provider='llmr'")
		for _, edit := range []bool{false, true} {
			_, args, err := p.turnCommand("codex", edit)
			line := strings.Join(args, " ")
			if err != nil || !strings.Contains(line, `windows.sandbox="`+mode+`"`) ||
				!strings.Contains(line, "--ignore-user-config") || !strings.Contains(line, "features.prefer_mxc=true") ||
				!strings.Contains(line, `forced_login_method="chatgpt"`) || !strings.Contains(line, `model_provider="openai"`) ||
				strings.Contains(line, "--sandbox read-only") == edit || strings.Contains(line, "--sandbox workspace-write") != edit ||
				strings.Contains(line, "danger-full-access") || strings.Contains(line, "llmr") {
				t.Fatalf("unexpected command: %q (%v)", args, err)
			}
		}
	}
	for _, invalid := range []string{"windows.sandbox='elevated --bad'", "windows.sandbox=3", "windows.sandbox='disabled'"} {
		write(p.home, invalid)
		if _, _, err := p.turnCommand("codex", false); err == nil {
			t.Fatal("accepted unsafe backend")
		}
	}
}

func TestPairConfigInspection(t *testing.T) {
	for _, tc := range []struct {
		name, dir, file, contents, want string
	}{
		{"empty settings", ".claude", "settings.json", "{}", ""},
		{"account", ".claude", "settings.local.json", `{"forceLoginMethod":"claudeai","env":{"LANG":"en_US"}}`, ""},
		{"key helper", ".claude", "settings.json", `{"apiKeyHelper":"sensitive"}`, checkClaude},
		{"provider env", ".claude", "settings.local.json", `{"env":{"Anthropic_Base_URL":"sensitive"}}`, checkClaude},
		{"duplicate env", ".claude", "settings.json", `{"env":{"OPENAI_API_KEY":"sensitive"},"env":{}}`, checkSettings},
		{"console", ".claude", "settings.local.json", `{"forceLoginMethod":"console"}`, checkClaude},
		{"invalid", ".claude", "settings.json", `{"env":`, checkSettings},
		{"inactive profile", ".codex", "config.toml", "model_provider = 'openai' # default\n[profiles.llmr]\nmodel_provider = 'llmr'\n[model_providers.llmr]\nenv_key = 'sensitive'\n", ""},
		{"quoted project", ".codex", "config.toml", `[projects."D:\\code"]` + "\ntrust_level = 'trusted'\n", ""},
		{"alternate login", ".codex", "config.toml", "forced_login_method='api'\n", checkCodex},
		{"profile selected", ".codex", "config.toml", "profile='llmr'\n", checkCodex},
		{"provider selected", ".codex", "config.toml", "model_provider='llmr'\n", checkCodex},
		{"dotted provider", ".codex", "config.toml", "model_providers.'openai'.base_url='sensitive'\n", checkCodex},
		{"inline provider", ".codex", "config.toml", "model_providers={openai={base_url='sensitive'}}", checkCodex},
		{"multiline feature list", ".codex", "config.toml", "features_allowed=[\n'cms',\n'ui'\n]\n", ""},
		{"endpoint", ".codex", "config.toml", `"openai_base_url"='sensitive'`, checkCodex},
		{"incomplete", ".codex", "config.toml", "[unknown\n", checkSettings},
		{"too large", ".codex", "config.toml", strings.Repeat(" ", configLimit+1), checkSettings},
		{"credential file ignored", ".codex", "auth.json", "must never inspect", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home, project := filepath.Join(root, "home"), filepath.Join(root, "project")
			for _, base := range []string{home, project} {
				if err := os.Mkdir(base, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"ProgramW6432", "ProgramFiles", "ProgramData"} {
				t.Setenv(name, root)
			}
			for _, dir := range []string{home, project} {
				configDir := filepath.Join(dir, tc.dir)
				if err := os.MkdirAll(configDir, 0700); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(configDir, tc.file)
				if err := os.WriteFile(path, []byte(tc.contents), 0600); err != nil {
					t.Fatal(err)
				}
				if got := billingBlock(home, project); got != tc.want {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestNestedPairSettings(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "app", "web")
	for _, k := range []string{"ProgramW6432", "ProgramFiles", "ProgramData"} {
		t.Setenv(k, root)
	}
	for _, dir := range []string{project, filepath.Join(root, ".codex")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".codex", "config.toml"), []byte("model_provider = 'other'"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := billingBlock(t.TempDir(), project); got != checkCodex {
		t.Fatalf("missed parent override: %q", got)
	}
}

func TestPairSettingsLink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "private")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".claude")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "settings.json")); err != nil {
		t.Skip("symlink creation unavailable")
	}
	if got := inspectSettings(root, ".claude", "settings.json", claudeBilling); got != checkSettings {
		t.Fatalf("unexpected result %q", got)
	}
}

func TestPairManagedFragments(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ClaudeCode", "managed-settings.d")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "site.json"), []byte(`{"env":{"CLAUDE_CODE_USE_VERTEX":"1"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := inspectManagedDir(root); got != checkClaude {
		t.Fatalf("unexpected result %q", got)
	}
}

func TestPairEnvironment(t *testing.T) {
	keep := []string{"PATH=x", "TEMP=t", "HOME=h", "USERPROFILE=u", "SystemRoot=s", "HTTPS_PROXY=p"}
	source := append(append([]string{}, keep...), "node_OPTIONS=n", "CODEX_CONFIG_OVERRIDE=c", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR=d", "ANTHROPIC_AUTH_TOKEN=a", "AWS_PROFILE=p", "AZURE_CLIENT_ID=i", "OPENAI_BASE_URL=b", "LLMR_URL=r", "OTHER_API_KEY=k", "BASH_ENV=s")
	if got := pairEnv(source); !reflect.DeepEqual(got, keep) {
		t.Fatalf("unexpected inherited environment %q", got)
	}
}
