package codingtools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAuthSummaries(t *testing.T) {
	for _, tc := range []struct {
		name, out, stderr string
		ok                bool
		state, billing    string
	}{
		{"claude", `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"max","email":"private"}`, "", true, "signed_in", "Claude Max"},
		{"claude", `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiKeySource":"ANTHROPIC_API_KEY"}`, "", true, "signed_in", "API key"},
		{"claude", `{"loggedIn":true,"authMethod":"api_key"}`, "", true, "signed_in", "API key"},
		{"claude", `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"ultra","apiKeySource":"none"}`, "", true, "signed_in", "Claude Ultra"},
		{"claude", `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiKeySource":null}`, "", true, "signed_in", "Claude Pro"},
		{"claude", `{"loggedIn":true,"apiProvider":"vertex","authMethod":"claude.ai","subscriptionType":"max"}`, "", true, "signed_in", "Check in CLI"},
		{"claude", `{"loggedIn":true,"authMethod":"private"}`, "", true, "signed_in", "Check in CLI"},
		{"claude", `{"loggedIn":false}`, "", false, "signed_out", "Check in CLI"},
		{"claude", `{"authMethod":"claude.ai"}`, "", true, "unknown", "Check in CLI"},
		{"claude", "private", "", false, "unknown", "Check in CLI"},
		{"codex", "", "Logged in using ChatGPT\n", true, "signed_in", "ChatGPT"},
		{"codex", "", "WARNING: startup path unavailable\r\nLogged in using ChatGPT\r\n", true, "signed_in", "ChatGPT"},
		{"codex", "Logged in using an API key - private", "", true, "signed_in", "API key"},
		{"codex", "", "Not logged in", false, "signed_out", "Check in CLI"},
		{"codex", "", "Logged in using ChatGPT", false, "unknown", "Check in CLI"},
		{"codex", "private", "private", true, "unknown", "Check in CLI"},
	} {
		state, billing := parse(tc.name, tc.out, tc.stderr, tc.ok)
		if state != tc.state || billing != tc.billing {
			t.Errorf("%s: got %q, %q want %q, %q", tc.name, state, billing, tc.state, tc.billing)
		}
	}
}

func TestConcurrentStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ready := make(chan string, 2)
	unblock := make(chan struct{})
	done := make(chan []Tool, 1)
	dir := t.TempDir()
	go func() {
		done <- statuses(ctx, dir, func(name, project string) command { return command{path: name} }, func(ctx context.Context, name string, c command, home string) (string, string) {
			ready <- name
			select {
			case <-unblock:
			case <-ctx.Done():
			}
			return "unknown", "Check in CLI"
		})
	}()
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("CLI probes did not run concurrently")
		}
	}
	close(unblock)
	s := <-done
	for i, name := range []string{"claude", "codex"} {
		if s[i].Name != name || !s[i].Installed || s[i].CanLaunch != (runtime.GOOS == "windows") {
			t.Fatal(s)
		}
	}
	missing := statuses(ctx, dir, func(string, string) command { return command{} }, nil)
	if b, err := json.Marshal(missing[0]); err != nil || string(b) != `{"name":"claude","installed":false,"state":"missing","billing":"Check in CLI","can_launch":false}` {
		t.Fatal(string(b), err)
	}
}

func TestFixedInteractiveCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project & (example)")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		login bool
		want  []string
	}{
		{"claude", true, []string{"auth", "login"}}, {"codex", true, []string{"login"}},
		{"claude", false, nil}, {"codex", false, nil},
	} {
		var called bool
		err := start(tc.name, dir, tc.login, func(name, project string) command {
			if name != tc.name || (!tc.login && project != dir) {
				t.Fatal(name, project)
			}
			return command{path: "mock"}
		}, func(c command, args []string, cwd string, env []string) error {
			called = true
			if cwd != dir || c.path != "mock" || !reflect.DeepEqual(args, tc.want) {
				t.Fatal(c, args, cwd)
			}
			return nil
		})
		if err != nil || !called {
			t.Fatal(tc, err)
		}
	}
	if start("claude --flag", dir, false, nil, nil) == nil || start("codex", ".", false, nil, nil) == nil {
		t.Fatal("unexpected command accepted")
	}
}

func TestSearchPathAndEnvironment(t *testing.T) {
	root := t.TempDir()
	project, cwd, trusted := filepath.Join(root, "project"), filepath.Join(root, "gateway"), filepath.Join(root, "tools")
	for _, dir := range []string{project, cwd, trusted} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	project, _ = filepath.EvalSymlinks(project)
	cwd, _ = filepath.EvalSymlinks(cwd)
	trusted, _ = filepath.EvalSymlinks(trusted)
	path := strings.Join([]string{".", "", cwd, project, trusted}, string(os.PathListSeparator))
	if got := safeDirs(path, excluded{cwd: cwd, project: project}); !reflect.DeepEqual(got, []string{trusted}) {
		t.Fatal(got)
	}
	if got := safeDirs(strings.Join([]string{root, project, trusted}, string(os.PathListSeparator)), excluded{cwd: root, project: project, cwdIsHomeOrRoot: true}); !reflect.DeepEqual(got, []string{trusted}) {
		t.Fatal(got)
	}
	env := accountEnv([]string{"Path=foo", "LLMR_CODEX_KEY=secret", "openai_base_url=gateway", "ANTHROPIC_API_KEY=secret", "CLAUDE_CONFIG_DIR=overlay", "CODEX_HOME=overlay", "CLAUDE_CODE_USE_BEDROCK=1", "NODE_OPTIONS=foo", "GEMINI_API_KEY=secret", "GOOGLE_API_KEY=secret", "DEEPSEEK_API_KEY=secret", "AWS_SESSION_TOKEN=secret", "HTTPS_PROXY=proxy"})
	if !reflect.DeepEqual(env, []string{"Path=foo", "HTTPS_PROXY=proxy"}) {
		t.Fatal("unexpected account environment")
	}
}

func TestMockCLI(t *testing.T) {
	mode := os.Getenv("LLMRTEST_MOCK_CLI")
	if mode == "" {
		return
	}
	if mode == "slow" {
		time.Sleep(10 * time.Second)
		os.Exit(1)
	}
	if mode == "large" {
		fmt.Print(strings.Repeat("x", 25000))
		os.Exit(0)
	}
	if strings.Join(os.Args[len(os.Args)-2:], " ") != "login status" {
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, "Logged in using an API key - private")
	os.Exit(0)
}

func TestProbeBoundsAndStderr(t *testing.T) {
	file, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := command{path: file, prefix: []string{"-test.run=^TestMockCLI$", "--"}}
	for _, mode := range []string{"normal", "large", "slow"} {
		t.Setenv("LLMRTEST_MOCK_CLI", mode)
		timeout := 5 * time.Second
		if mode == "slow" {
			timeout = 100 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		state, billing := probe(ctx, "codex", c, t.TempDir())
		cancel()
		if mode == "normal" && (state != "signed_in" || billing != "API key") {
			t.Fatal(state, billing)
		}
		if mode != "normal" && state != "unknown" {
			t.Fatal(mode, state)
		}
	}
}
