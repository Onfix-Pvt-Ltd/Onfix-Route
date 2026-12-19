package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLabBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	_, count := pairedModels(t, "screen")
	cases := browserControls()[:12]
	cases[1].Group = cases[0].Group
	file := filepath.Join(t.TempDir(), "study.json")
	raw, _ := json.Marshal(cases)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", "lab.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_BROWSER_CASES="+file)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if count.Load() != 26 {
		t.Fatal("expected only two probes and 24 comparison requests", count.Load())
	}
	t.Log(string(out))
}
