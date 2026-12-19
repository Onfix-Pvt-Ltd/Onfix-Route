package gateway

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// The fixture has no provider. Exercise real browser approvals with staged
// evidence and a disposable SQLite database. No clock override is shipped.
func TestRolloutBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	f := rolloutFixture(t, t.TempDir())
	rolloutMature(f)
	run := func(mode string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "node", "../../tests/e2e/rollout.cjs", mode)
		cmd.Env = append(os.Environ(), "LLMR_TEST_ORIGIN="+f.base, "LLMR_TEST_LOGIN="+f.admin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		t.Log(string(out))
	}
	run("advance")
	v := rolloutRead(f)
	if v.Profile == nil || v.Profile.Percent != 5 || v.Gate.Ready || len(v.Stages) != 2 {
		t.Fatal("browser did not approve exactly one stage")
	}
	sel, err := f.selectFor("", v.Profile.Candidate)
	if err != nil {
		t.Fatal(err)
	}
	sel.pilot = v.Profile
	for _, id := range []string{"dec_review_one", "dec_review_two"} {
		cost := .25
		f.finishPilot(sel, Receipt{ID: id, At: time.Now().UTC(), PilotPercent: 5, PilotCandidate: true, Experiment: v.Profile.Version, Cost: &cost, FirstMS: 100, TotalMS: 600, Status: "completed"}, "")
	}
	run("review")
	v = rolloutRead(f)
	if v.Profile != nil || len(v.Events) < 2 || v.Events[0].To != "Pin" || v.Events[1].To != "Paused" {
		t.Fatal("missing stop / pause events")
	}
	var frozen bool
	if err := f.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM frozen_runs WHERE run='run_rollout_fixture')").Scan(&frozen); err != nil || !frozen {
		t.Fatal("negative review did not quarantine report", err)
	}
}
