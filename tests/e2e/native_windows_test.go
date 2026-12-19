package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNativeBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	// Resolve the browser driver before isolating the gateway's PATH.
	browser := exec.CommandContext(t.Context(), "node", "native.cjs")
	browser.Env = os.Environ()
	bin, home := t.TempDir(), t.TempDir()
	path := filepath.Join(bin, "claude.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", path, "./testdata/native")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex.exe", "node.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), b, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"HOME", "USERPROFILE", "ProgramFiles", "ProgramW6432", "ProgramData"} {
		t.Setenv(key, home)
	}
	t.Setenv("PATH", bin)
	t.Setenv("OPENAI_API_KEY", "never-inherit")
	t.Setenv("ANTHROPIC_API_KEY", "never-inherit")
	root := filepath.Join(t.TempDir(), "SmartServe")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir := launchEditor(t)
	browser.Env = append(browser.Env, "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_FOLDER="+root, "LLMR_TEST_TOOLS="+bin)
	out, err := browser.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
