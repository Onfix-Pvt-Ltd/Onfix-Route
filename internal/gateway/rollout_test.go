package gateway

import (
	"fmt"
	"testing"
	"time"

	"llmr.local/pkg/route"
)

// Fixture evidence is synthetic and isolated in the test's temporary state.
// The two local models have verified revisions and approved deployment seals.
func rolloutFixture(t *testing.T, dir string) *fixture {
	t.Helper()
	f := setup(t, dir)
	s := f.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	now := time.Now().UTC()
	price := 1.0
	ref := route.Model{ID: "ref", Label: "Reference", Model: "ref", Kind: "custom", Protocol: "chat", Local: true, Verified: true, BaseURL: "http://127.0.0.1:43210/v1", Revision: "rev-ref", InputRate: &price, OutputRate: &price}
	alt := ref
	alt.ID, alt.Label, alt.Model, alt.Revision = "alt", "Challenger", "alt", "rev-alt"
	cfg.Models = append(cfg.Models, ref, alt)
	cfg.Pinned = ref.ID
	p := &PilotProfile{Version: "pilot_rollout_fixture", RunID: "run_rollout_fixture", Reference: ref.ID, ReferenceLabel: ref.Label, Candidate: alt.ID, CandidateLabel: alt.Label, ReferenceRevision: ref.Revision, CandidateRevision: alt.Revision, Origin: ref.BaseURL, Baseline: 1, Mode: "pilot", Percent: 1, Expires: now.Add(3 * 24 * time.Hour), First: 3000, Total: 8000, Limit: comparisonLimit, ShadowCount: 1}
	cfg.Experiment = p
	if _, err := s.db.Exec("INSERT INTO comparisons(id, summary) VALUES(?,?)", p.RunID, []byte(`{"id":"run_rollout_fixture","status":"complete"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO approved_models(run,baseline,alternative) VALUES(?,?,?)", p.RunID, f.selectionSeal(selection{model: ref}), f.selectionSeal(selection{model: alt})); err != nil {
		t.Fatal(err)
	}
	if err := s.save(cfg); err != nil {
		t.Fatal(err)
	}
	return f
}

func rolloutRead(f *fixture) RolloutStatus {
	f.t.Helper()
	return comparisonDecode[RolloutStatus](f.t, f.send("/admin/rollout", f.admin, nil, 200))
}

func rolloutMature(f *fixture) {
	f.t.Helper()
	s := f.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.progress.Stages) == 0 {
		f.t.Fatal("missing rollout stage")
	}
	stage := &s.progress.Stages[len(s.progress.Stages)-1]
	mature := time.Now().UTC().Add(-25 * time.Hour)
	stage.Started = mature.Add(-time.Hour)
	stage.Completed, stage.Reviewed, stage.Spend = route.ReviewTarget, route.ReviewTarget, 30
	stage.LastSample = &mature
	s.progress.Reviews = []RolloutReview{}
	s.progress.Recent = make([]float64, route.ReviewTarget)
	for i := range s.progress.Recent {
		s.progress.Recent[i] = .5
	}
}

func TestRolloutManualStages(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	var state RolloutStatus
	state = rolloutRead(f)
	if state.Profile == nil || state.Profile.Percent != 1 || state.Gate.Ready || state.Gate.Next != 5 || len(state.Stages) != 1 || state.Gate.Remaining != 60 {
		t.Fatalf("unexpected initial pilot: %+v", state)
	}
	version := state.Profile.Version
	advance := func(key, ver string, from, to, code int) {
		f.send("/admin/rollout/advance", key, object{"version": ver, "from": from, "to": to}, code)
	}
	f.send("/admin/rollout", f.store.key, nil, 401)
	advance(f.store.key, version, 1, 5, 401)
	f.send("/admin/rollout/stop", f.store.key, object{"version": version}, 401)
	advance(f.admin, version, 1, 5, 409)
	for _, percent := range []int{1, 5, 25} {
		next := route.NextPercent(percent)
		rolloutMature(f)
		before := rolloutRead(f)
		if !before.Gate.Ready || before.Gate.Next != next || before.Gate.Remaining != 0 || before.Gate.Savings == nil || *before.Gate.Savings != .5 || before.Gate.ReadyAt == nil {
			t.Fatalf("stage %d is mature: %+v", percent, before)
		}
		advance(f.admin, "stale_version", percent, next, 409)
		advance(f.admin, version, 0, next, 409)
		advance(f.admin, version, percent, next+1, 409)
		advance(f.admin, version, percent, next, 200)
		state = rolloutRead(f)
		if state.Profile == nil || state.Profile.Percent != next || state.Profile.Version != version || state.Gate.Ready || len(state.Stages) != len(before.Stages)+1 {
			t.Fatalf("stage change failed: %+v", state)
		}
		latest := state.Stages[len(state.Stages)-1]
		prior := state.Stages[len(state.Stages)-2]
		if latest.Percent != next || latest.Completed != 0 || latest.Reviewed != 0 || latest.Spend != 0 || latest.LastSample != nil || prior.Percent != percent || prior.Reviewed != 60 || len(state.Reviews) != 0 {
			t.Fatalf("stage evidence crossed boundaries: %+v", state)
		}
		advance(f.admin, version, percent, next, 409)
	}
	if state.Gate.Next != 0 {
		t.Fatal("terminal stage still has an advance")
	}
	f.send("/admin/rollout/stop", f.admin, object{"version": "stale_version"}, 409)
	f.send("/admin/rollout/stop", f.admin, object{"version": version}, 200)
	state = rolloutRead(f)
	if state.Profile != nil || state.Gate.Ready || len(state.Events) == 0 || f.state().Pinned != "ref" {
		t.Fatalf("stop did not return to the reference and retain history: %+v", state)
	}
	advance(f.admin, version, 1, 5, 409)
}

func TestRolloutPromotionBlocksPending(t *testing.T) {
	dir := t.TempDir()
	f := rolloutFixture(t, dir)
	version := rolloutRead(f).Profile.Version
	rolloutMature(f)
	if _, err := f.store.db.Exec("INSERT INTO pilot_pending(id,run) VALUES(?,?)", "dec_pending", "run_rollout_fixture"); err != nil {
		t.Fatal(err)
	}
	state := rolloutRead(f)
	if state.InFlight != 1 || state.Gate.Ready {
		t.Fatalf("pending monitored request did not block promotion: %+v", state)
	}
	f.send("/admin/rollout/advance", f.admin, object{"version": version, "from": 1, "to": 5}, 409)
	f.close()
	f.close = nil
	f = setup(t, dir)
	state = rolloutRead(f)
	if state.Profile == nil || state.Profile.Mode != "paused" || state.Gate.Ready {
		t.Fatalf("interrupted monitored request should pause after restart: %+v", state)
	}
	f.send("/admin/rollout/advance", f.admin, object{"version": version, "from": 1, "to": 5}, 409)
}

func TestRolloutPromotionValidatesHoldout(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired_%v", expired), func(t *testing.T) {
			f := rolloutFixture(t, t.TempDir())
			rolloutMature(f)
			version := rolloutRead(f).Profile.Version
			if expired {
				f.store.mu.Lock()
				p := *f.store.cfg.Experiment
				p.Expires = time.Now().UTC().Add(-time.Second)
				f.store.cfg.Experiment = &p
				f.store.mu.Unlock()
			} else if _, err := f.store.db.Exec("DELETE FROM approved_models WHERE run=?", "run_rollout_fixture"); err != nil {
				t.Fatal(err)
			}
			f.send("/admin/rollout/advance", f.admin, object{"version": version, "from": 1, "to": 5}, 409)
			state := rolloutRead(f)
			if state.Profile != nil && state.Profile.Percent == 5 || state.Gate.Ready {
				t.Fatalf("invalid holdout permitted advancement: %+v", state)
			}
		})
	}
}

func TestRolloutReadOnlyDemos(t *testing.T) {
	f := setup(t, t.TempDir())
	live := rolloutRead(f)
	if live.Simulation || live.Profile != nil || live.Gate.Ready || live.Gate.Needed != 60 || live.Gate.Remaining != 60 || live.Stages == nil || live.Reviews == nil || live.Events == nil {
		t.Fatalf("invalid empty status: %+v", live)
	}
	for _, demo := range []string{"ready", "collecting", "waiting", "full", "paused"} {
		state := comparisonDecode[RolloutStatus](t, f.send("/admin/rollout?demo="+demo, f.admin, nil, 200))
		if !state.Simulation || state.Profile == nil || state.Gate.Ready != (demo == "ready") {
			t.Fatalf("invalid demo %s: %+v", demo, state)
		}
		f.send("/admin/rollout/advance", f.admin, object{"version": state.Profile.Version, "from": state.Profile.Percent, "to": state.Gate.Next}, 409)
		f.send("/admin/rollout/stop", f.admin, object{"version": state.Profile.Version}, 409)
	}
	if state := rolloutRead(f); state.Profile != nil || state.Simulation || len(state.Events) != 0 {
		t.Fatalf("demo changed live state: %+v", state)
	}
}
