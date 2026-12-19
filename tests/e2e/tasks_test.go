package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"llmr.local/eval/whole"
)

func TestWholeTasksCLI(t *testing.T) {
	_, dir := launch(t)
	_, count := pairedModels(t, "screen")
	dest := filepath.Join(dir, "local-report.json")
	raw := cli(t, "lab", "-dir", dir, "tasks", "-json", "-out", dest)
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{data, []byte(raw)} {
		var r whole.Report
		if err := json.Unmarshal(b, &r); err != nil || !r.Simulated || r.Candidate.Successful != 22 || r.Baseline.Successful != 22 || len(r.Checks) != 3 {
			t.Fatal("incomplete CLI results", err)
		}
		if _, err := whole.Review(r); err != nil {
			t.Fatal("cannot open saved results", err)
		}
	}
	if count.Load() != 2 {
		t.Fatal("test contacted an installed provider")
	}
}

func TestWholeBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	_, count := pairedModels(t, "screen")
	cmd := exec.CommandContext(t.Context(), "node", "tasks.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if count.Load() != 2 {
		t.Fatal("test contacted an installed provider")
	}
	t.Log(string(out))
}
