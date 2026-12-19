package gateway

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func settleControl(f *fixture, sel selection, id string, usd float64) {
	r := Receipt{ID: id, Experiment: sel.pilot.Version, PilotPercent: sel.pilot.Percent, PilotCandidate: true, At: time.Now().UTC(), Cost: &usd, FirstMS: 35, TotalMS: 240, Status: "completed"}
	f.finishPilot(sel, r, "")
}

func testedCandidate(f *fixture) selection {
	f.t.Helper()
	sel, err := f.selectFor("", "alt")
	if err != nil {
		f.t.Fatal(err)
	}
	sel.pilot = f.state().Experiment
	return sel
}

func TestRolloutReviewSurvivesRotationAndRestart(t *testing.T) {
	dir := t.TempDir()
	f := rolloutFixture(t, dir)
	sel := testedCandidate(f)
	for i := range 65 {
		settleControl(f, sel, fmt.Sprintf("review-%d", i), .25)
	}
	v := rolloutRead(f)
	if v.Stages[0].Completed != 65 || len(v.Reviews) != 60 || v.Reviews[0].ID != "review-59" || v.Stages[0].LastSample == nil || !v.Stages[0].LastSample.Equal(v.Reviews[0].At) {
		t.Fatal("review window moved past first 60")
	}
	f.send("/admin/tests/feedback", f.admin, object{"id": "review-64", "correct": true}, 200)
	if rolloutRead(f).Stages[0].Reviewed != 0 {
		t.Fatal("later easy answers replaced the preselected sample")
	}
	f.send("/admin/clear", f.admin, object{}, 200)
	f.close()
	f.close = nil
	f = setup(t, dir)
	if len(f.state().Receipts) != 0 || len(rolloutRead(f).Reviews) != 60 {
		t.Fatal("lost pending sample")
	}
	feedback := func(id string, correct bool, status int) {
		f.send("/admin/tests/feedback", f.admin, object{"id": id, "correct": correct}, status)
	}
	feedback("not-a-decision", true, 400)
	feedback("review-0", true, 200)
	feedback("review-0", true, 409)
	v = rolloutRead(f)
	if v.Stages[0].Reviewed != 1 || len(v.Reviews) != 59 || v.Gate.Ready {
		t.Fatal("review counted more than once")
	}
	feedback("review-0", false, 200)
	if v = rolloutRead(f); v.Profile.Mode != "paused" || v.Gate.Ready {
		t.Fatal("late correction failed to halt rollout")
	}
}

func TestRolloutRecentSpendCanPauseDespiteCheapHistory(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	sel := testedCandidate(f)
	for i := range 20 {
		settleControl(f, sel, fmt.Sprintf("steady-%d", i), .02)
	}
	for i := range 9 {
		settleControl(f, sel, fmt.Sprintf("expensive-%d", i), 1)
	}
	if rolloutRead(f).Profile.Mode != "pilot" {
		t.Fatal("early pause")
	}
	settleControl(f, sel, "expensive-9", 1)
	v := rolloutRead(f)
	if v.Profile.Mode != "paused" || !strings.Contains(v.Profile.Reason, "last ten") || v.Profile.Measured/float64(v.Profile.Served) >= v.Profile.Baseline {
		t.Fatal("rolling spend did not catch a recent increase", v.Profile)
	}
}

func TestRolloutStaleSelectionAndInFlightStop(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	old := testedCandidate(f)
	rolloutMature(f)
	f.send("/admin/rollout/advance", f.admin, object{"version": old.pilot.Version, "from": 1, "to": 5}, 200)
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	req.Header.Set("X-LLMR-Task", "private-invoice")
	r := newReceipt(old, true)
	if _, denial := f.admitSelected(req, old, []byte("{}"), &r, nil, false); denial == nil || denial.code != "profile_changed" {
		t.Fatal("stale cohort was admitted")
	}
	current := testedCandidate(f)
	r = newReceipt(current, true)
	lease, denial := f.admitSelected(req, current, []byte("{}"), &r, nil, false)
	if denial != nil || rolloutRead(f).InFlight != 1 {
		t.Fatal("missing pending marker", denial)
	}
	f.send("/admin/rollout/stop", f.admin, object{"version": current.pilot.Version}, 200)
	r.Status = "interrupted"
	lease.settle(&r)
	f.finishPilot(current, r, "Interrupted in flight.")
	if v := rolloutRead(f); v.Profile != nil || len(v.Reviews) != 0 || len(v.Stages) != 0 {
		t.Fatal("stopped rollout returned")
	}
	if n, e := f.store.pending(current.pilot.RunID); e != nil || n != 0 {
		t.Fatal("stale marker", n, e)
	}
	var frozen bool
	if err := f.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM frozen_runs WHERE run=?)", current.pilot.RunID).Scan(&frozen); err != nil || !frozen {
		t.Fatal("late failure failed to quarantine old run", err)
	}
}

func TestRolloutLegacyPilotStartsWithEmptySample(t *testing.T) {
	dir := t.TempDir()
	f := rolloutFixture(t, dir)
	p := *f.store.cfg.Experiment
	p.Served = 70
	p.Measured = .005
	f.store.cfg.Experiment = &p
	if err := f.store.save(f.store.cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.Exec("UPDATE config SET snapshot=CAST(json_remove(CAST(snapshot AS TEXT),'$.rollout') AS BLOB)"); err != nil {
		t.Fatal(err)
	}
	f.close()
	f.close = nil
	f = setup(t, dir)
	v := rolloutRead(f)
	if v.Profile.Percent != 1 || v.Profile.Served != 70 || len(v.Stages) != 1 || v.Stages[0].Completed != 0 || v.Gate.Ready || len(v.Reviews) != 0 {
		t.Fatal("legacy stage credited without reviews")
	}
}
