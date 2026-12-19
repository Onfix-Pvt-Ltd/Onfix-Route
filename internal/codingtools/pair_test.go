package codingtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const marketFixture = `[{"name":"openai-codex","source":"github","repo":"openai/codex-plugin-cc","installLocation":"private"}]`
const pluginFixture = `[{"id":"codex@openai-codex","enabled":true,"scope":"user","installPath":"private"}]`

func TestPairDependencies(t *testing.T) {
	for raw, want := range map[string]string{"v18.17.1": "old", "v18.18.0": "ready", "v24.21.0\r\n": "ready", "v18.18.0-beta": "unknown", "nope": "unknown", "v999garbage": "unknown"} {
		if got := nodeState(raw); got != want {
			t.Errorf("node %q got %q", raw, got)
		}
	}
	for _, tc := range []struct{ market, list, want string }{
		{"[]", "[]", "missing"},
		{marketFixture, pluginFixture, "ready"},
		{marketFixture, "[]", "missing"},
		{"[]", pluginFixture, "conflict"},
		{strings.ReplaceAll(marketFixture, "openai/", "unrelated/"), "[]", "conflict"},
		{marketFixture, strings.ReplaceAll(pluginFixture, "user", "project"), "conflict"},
		{marketFixture, strings.ReplaceAll(pluginFixture, "true", "false"), "disabled"},
		{marketFixture, strings.ReplaceAll(pluginFixture, "openai-codex", "other"), "conflict"},
		{marketFixture, "null", "unknown"},
		{marketFixture, `[{}]`, "unknown"},
		{"private", "[]", "unknown"},
	} {
		if got := pluginState(tc.market, tc.list); got != tc.want {
			t.Errorf("plugin %s wanted %s", got, tc.want)
		}
	}
}

func pairFixture(t *testing.T) *pairSession {
	t.Helper()
	home, project := t.TempDir(), t.TempDir()
	for _, k := range []string{"ProgramW6432", "ProgramFiles", "ProgramData"} {
		t.Setenv(k, home)
	}
	p := &pairSession{home: home, project: project, claude: command{path: "claude"}, codex: command{path: "codex"}, node: command{path: "node"}, env: []string{"PATH=test"}}
	p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
		if dir != home || !reflect.DeepEqual(env, p.env) {
			t.Error("unsafe probe environment")
		}
		switch c.path + " " + strings.Join(args, " ") {
		case "claude auth status --json":
			return `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","email":"private"}`, "", true
		case "codex login status":
			return "", "warning private\nLogged in using ChatGPT\n", true
		case "node --version":
			return "v20.0.0", "", true
		case "claude plugin list --json":
			return pluginFixture, "", true
		case "claude plugin marketplace list --json":
			return marketFixture, "", true
		}
		t.Error("unexpected invocation")
		return "", "", false
	}
	p.open = func(command, []string, string, []string) error { t.Error("unexpected terminal"); return nil }
	return p
}

func TestPairInteractions(t *testing.T) {
	p := pairFixture(t)
	s := p.check(t.Context())
	raw, _ := json.Marshal(s)
	if !s.Ready || s.CanInstall || strings.Contains(string(raw), "private") {
		t.Fatal("readiness or privacy failure")
	}
	s.CanLaunch = true
	valid := func() bool { return true }
	for _, action := range []string{"review", "challenge", "delegate"} {
		opened := 0
		p.open = func(c command, args []string, dir string, env []string) error {
			opened++
			if c.path != "claude" || dir != p.project || !reflect.DeepEqual(env, p.env) ||
				!reflect.DeepEqual(args, []string{"--setting-sources", "user", "--permission-mode", "default", "--append-system-prompt", pairInstruction(action)}) {
				t.Error("wrong handoff")
			}
			task := args[len(args)-1]
			if !strings.Contains(task, "codex:codex-rescue") || !strings.Contains(task, "read-only") || !strings.Contains(task, "stop") {
				t.Error("missing delegation instructions")
			}
			return nil
		}
		if err := p.start(t.Context(), action, s, valid); err != nil || opened != 1 {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"install", "--print", "run", "review --model anything", ""} {
		if err := p.start(t.Context(), action, s, valid); err == nil {
			t.Fatal("unexpected action")
		}
	}
	if err := p.start(t.Context(), "review", s, func() bool { return false }); err == nil {
		t.Fatal("forgotten approval")
	}
	if err := os.Mkdir(filepath.Join(p.project, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.project, ".codex", "config.toml"), []byte("profile='paid'"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.start(t.Context(), "review", s, valid); err == nil {
		t.Fatal("config changed during probes")
	}
}

func TestPairNoFallback(t *testing.T) {
	p := pairFixture(t)
	original := p.run
	for _, tc := range []struct{ probe, out string }{
		{"codex login status", "Logged in using an API key - private"},
		{"codex login status", "Not logged in"},
		{"claude auth status --json", `{"loggedIn":true,"authMethod":"api_key"}`},
		{"claude auth status --json", `{"loggedIn":true,"authMethod":"oauth"}`},
		{"claude auth status --json", `{"loggedIn":true,"authMethod":"oauth","subscriptionType":"pro","apiProvider":"vertex"}`},
		{"claude auth status --json", "private"},
		{"node --version", "v18.17.3"},
		{"claude plugin marketplace list --json", "[]"},
		{"claude plugin list --json", "{}"},
	} {
		p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
			if tc.probe == c.path+" "+strings.Join(args, " ") {
				return tc.out, "", true
			}
			return original(ctx, c, args, dir, env)
		}
		s := p.check(t.Context())
		if s.Ready || s.CanInstall || s.Reason == "" || strings.Contains(s.Reason, "private") {
			t.Errorf("failed open on %s", tc.probe)
		}
		s.CanLaunch = true
		if err := p.start(t.Context(), "review", s, func() bool { return true }); err == nil {
			t.Fatal("bypassed billing block")
		}
	}
}

func TestPairInstallIsScoped(t *testing.T) {
	p := pairFixture(t)
	original := p.run
	p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
		if strings.Join(args, " ") == "plugin list --json" {
			return "[]", "", true
		}
		return original(ctx, c, args, dir, env)
	}
	s := p.check(t.Context())
	if s.Ready || !s.CanInstall {
		t.Fatal("incorrect setup state")
	}
	for _, ok := range []bool{false, true} {
		p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
			if c.path != "claude" || dir != p.home || strings.Join(args, " ") != "plugin install codex --marketplace openai/codex-plugin-cc --scope user --json" {
				t.Error("unsafe install")
			}
			if ok {
				return `{"outcome":"ok","pluginId":"codex@openai-codex","scope":"user"}`, "", true
			}
			return "private", "private", false
		}
		err := p.start(t.Context(), "install", s, func() bool { return true })
		if (err == nil) != ok || (err != nil && strings.Contains(err.Error(), "private")) {
			t.Fatal("install result")
		}
	}
}
