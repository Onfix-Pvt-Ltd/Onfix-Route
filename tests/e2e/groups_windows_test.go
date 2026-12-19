package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGroupChatBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	// Resolve the browser driver before exposing only the fixture tools.
	browser := exec.CommandContext(t.Context(), "node", "groups.cjs")
	browser.Env = os.Environ()
	bin, home, scratch := t.TempDir(), t.TempDir(), t.TempDir()
	claude := filepath.Join(bin, "claude.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", claude, "./testdata/groups")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	fixture, err := os.ReadFile(claude)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex.exe"), fixture, 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(key, scratch)
	}
	t.Setenv("PATH", bin)
	// The fixture rejects inherited account overrides.
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "AWS_ACCESS_KEY_ID", "LLMR_TEST_SECRET"} {
		t.Setenv(key, "never-inherit")
	}
	dir := launchEditor(t)
	browser.Env = append(browser.Env, "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_TOOLS="+bin)
	out, err := browser.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
