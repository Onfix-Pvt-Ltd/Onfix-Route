package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The browser supplies all provider states and intercepts every inference.
func TestReliabilityBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	cmd := exec.CommandContext(t.Context(), "node", "reliability.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
