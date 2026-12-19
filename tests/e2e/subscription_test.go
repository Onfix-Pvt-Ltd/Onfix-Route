package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSubscriptionBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	dir := launchEditor(t)
	root := filepath.Join(t.TempDir(), "SmartServe")
	for _, name := range []string{"src", "tests", "docs", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{".git/HEAD": "ref: refs/heads/main\n", "README.md": "private fixture", "package.json": "{}", "src/availability.js": studioSource} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "node", "subscription.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_FOLDER="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
