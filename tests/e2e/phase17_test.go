package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSourceControlBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("enable browser tests with Playwright")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires Git")
	}
	browser := exec.CommandContext(t.Context(), "node", "phase17.cjs")
	browser.Env = os.Environ()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	dir := launchEditor(t)
	root := filepath.Join(t.TempDir(), "SmartServe")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	browser.Env = append(browser.Env, "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_SOURCE_FIXTURE="+root)
	out, err := browser.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
