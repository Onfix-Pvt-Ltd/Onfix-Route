package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"llmr.local/pkg/lab"
)

// Reuse the existing 300-task loopback trial. No additional grading or
// provider calls are permitted when a comparison is exported and replayed.
func matchPilotCLI(t *testing.T, run string, ids []string) {
	t.Helper()
	var file lab.MatchFile
	if json.Unmarshal([]byte(cli(t, "lab", "template", "-id", run)), &file) != nil || len(file.Decisions) != 300 || file.Models[1] != ids[1] {
		t.Fatal("failed to export pilot choices")
	}
	file.Router, file.Version = "Fixed challenger", "1.0"
	zero, none := 0.0, 0
	for i := range file.Decisions {
		d := &file.Decisions[i]
		d.Status, d.Model = "routed", ids[1]
		d.DecisionMS, d.DecisionUSD, d.ExtraCalls = &zero, &zero, &none
	}
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "decisions.json")
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var match lab.MatchReport
	if json.Unmarshal([]byte(cli(t, "lab", "match", "-id", run, "-file", name, "-budget-usd", "0.006", "-json")), &match) != nil || match.MatrixID != file.MatrixID || match.Source.Illustrative || match.Budget == nil || len(match.Rows) != 300 || match.Overall.Groups != 53 {
		t.Fatal("incomplete match")
	}
	m := match.Overall
	if m.Candidate.Successful != 300 || m.Baseline.Successful != 296 || m.CandidateOnly != 4 || m.BaselineOnly != 0 || m.Both != 296 || m.Neither != 0 || m.Changed != 4 || match.Shuffle.Successful != 296 || m.Savings == nil || *m.Savings >= 0 {
		t.Fatalf("unexpected result against the cheaper fixed control %+v", m)
	}
	if b := match.Budget; b.Candidate.Successful != 216 || b.Candidate.Attempted != 216 || b.Baseline.Successful != 220 || b.Baseline.Attempted != 222 {
		t.Fatalf("unexpected budget result %+v", b)
	}
	t.Logf("Paired pilot rules %d vs fixed challenger %d, costs per success %.9f / %.9f, savings %.4f%%. At $0.006 rules %d/%d attempted, baseline %d/%d attempted, out of 300.", m.Candidate.Successful, m.Baseline.Successful, *m.Candidate.PerSuccessUSD, *m.Baseline.PerSuccessUSD, *m.Savings*100, match.Budget.Candidate.Successful, match.Budget.Candidate.Attempted, match.Budget.Baseline.Successful, match.Budget.Baseline.Attempted)
}

func TestMatchBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	cmd := exec.CommandContext(t.Context(), "node", "match.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
