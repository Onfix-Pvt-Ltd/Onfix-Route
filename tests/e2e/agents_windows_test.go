package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAgentsBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	// Exercise the shipped executable, including the MCP stdio subcommand.
	browser := exec.CommandContext(t.Context(), "node", "agents.cjs")
	browser.Env = os.Environ()
	build := func(dest, src string) {
		cmd := exec.CommandContext(t.Context(), "go", "build", "-o", dest, src)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	if os.Getenv("LLMR_STUDIO_BINARY") == "" {
		app := filepath.Join(t.TempDir(), "llmr.exe")
		build(app, "../../cmd/llmr")
		t.Setenv("LLMR_STUDIO_BINARY", app)
	}
	bin, home, scratch := t.TempDir(), t.TempDir(), t.TempDir()
	claude := filepath.Join(bin, "claude.exe")
	build(claude, "./testdata/agents")
	data, err := os.ReadFile(claude)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex.exe"), data, 0700); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "SeatPlan")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".git", "HEAD"), []byte("ref: refs/heads/feature/last-seat\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "fixture.txt"), []byte("A disposable checkout.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
		t.Setenv(k, home)
	}
	for _, k := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(k, scratch)
	}
	t.Setenv("PATH", bin)
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CONFIG_DIR", "AWS_ACCESS_KEY_ID", "LLMR_TEST_SECRET", "LLMR_TURN_SECRET", "LLMR_TURN_ENDPOINT"} {
		t.Setenv(k, "never-inherit")
	}
	dir := launchEditor(t)
	browser.Env = append(browser.Env, "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_TOOLS="+bin, "LLMR_TEST_PROJECT="+project)
	out, err := browser.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
