package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"llmr.local/internal/gateway"
)

func TestScorecardCLI(t *testing.T) {
	_, dir := launch(t)
	_, count := pairedModels(t, "screen")
	before := cli(t, "receipts")
	dest := filepath.Join(dir, "card.local.json")
	raw := cli(t, "lab", "scorecard", "-json", "-candidate", "learned", "-budget-usd", "1", "-incidents", "contract", "-tasks", "../../bench/results/windows-whole-tasks.json", "-study", "../../examples/usability.json", "-out", dest)
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range [][]byte{data, []byte(raw)} {
		var rep gateway.ScorecardReport
		if err := json.Unmarshal(v, &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Verdict != "Stop and investigate" || rep.Assigned != 300 || rep.Latency != nil || rep.Candidate != "learned" || len(rep.Comparisons) != 2 || rep.Comparisons[0].Budget == nil || rep.Whole == nil || rep.Whole.Passed != 3 || rep.Study == nil || rep.Study.Recorded != 0 {
			t.Fatal("invalid integrated report")
		}
	}
	if before != cli(t, "receipts") || count.Load() != 2 {
		t.Fatal("scorecard used an installed provider")
	}
}

func TestScorecardBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	_, count := pairedModels(t, "screen")
	cmd := exec.CommandContext(t.Context(), "node", "scorecard.cjs")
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
