package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestChangesBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	dir := launchEditor(t)
	browser := exec.CommandContext(t.Context(), "node", "changes.cjs")
	browser.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_CHANGE_FIXTURE="+t.TempDir())
	out, err := browser.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
