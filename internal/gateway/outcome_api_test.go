package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"llmr.local/pkg/route"
)

type outcomeCredential struct {
	Key              string `json:"key"`
	GrantID          string `json:"grant_id"`
	ProfileVersion   string `json:"profile_version"`
	EvaluatorVersion string `json:"evaluator_version"`
}

func readOutcomes(f *fixture) OutcomeStatus {
	f.t.Helper()
	return comparisonDecode[OutcomeStatus](f.t, f.send("/admin/outcomes", f.admin, nil, 200))
}

func issueOutcomes(f *fixture, version, grant, evaluator string) outcomeCredential {
	f.t.Helper()
	issued := comparisonDecode[outcomeCredential](f.t, f.send("/admin/outcomes/issue", f.admin, object{
		"profile_version": version, "grant_id": grant, "evaluator_version": evaluator,
	}, 200))
	if issued.Key == "" || issued.GrantID == "" || issued.ProfileVersion != version || issued.EvaluatorVersion != evaluator {
		f.t.Fatal("incomplete outcome credential")
	}
	return issued
}

// These are synthetic settled completions in a disposable pilot. Only
// inference is bypassed; outcomes and reviews go through authenticated HTTP.
func outcomeCompletion(f *fixture, decision, task string) OutcomeRequest {
	f.t.Helper()
	sel, err := f.selectFor("", "alt")
	if err != nil {
		f.t.Fatal(err)
	}
	f.store.mu.RLock()
	sel.pilot = f.store.snapshot().Experiment
	f.store.mu.RUnlock()
	cost := .25
	r := newReceipt(sel, true)
	r.ID, r.Experiment, r.PilotPercent = decision, sel.pilot.Version, sel.pilot.Percent
	r.PilotCandidate, r.Workload, r.Status = true, "invoice", "completed"
	r.Session, r.TaggedTask = f.jobs.digest("session", []byte(task)), task != ""
	r.Cost, r.FirstMS, r.TotalMS = &cost, 35, 240
	f.finishPilot(sel, r, "")
	return OutcomeRequest{DecisionID: decision, TaskID: task, EvaluatorVersion: "invoice-v1", Result: "correct"}
}

func submitOutcome(f *fixture, key string, in OutcomeRequest) OutcomeAck {
	f.t.Helper()
	return comparisonDecode[OutcomeAck](f.t, f.send("/llmr/v1/outcomes", key, in, 200))
}

func TestOutcomesAuthRotationAndEvaluatorLock(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	version := rolloutRead(f).Profile.Version
	in := outcomeCompletion(f, "dec_sample_one", "private-task-one")
	issue := func(key, ver, grant, ev string, code int) {
		f.send("/admin/outcomes/issue", key, object{
			"profile_version": ver, "grant_id": grant, "evaluator_version": ev,
		}, code)
	}
	f.send("/admin/outcomes", f.store.key, nil, 401)
	issue(f.store.key, version, "", "invoice-v1", 401)
	issue(f.admin, "stale-profile", "", "invoice-v1", 409)
	for _, invalid := range []string{"", " bad", "eval/v1", "é", strings.Repeat("a", 65)} {
		issue(f.admin, version, "", invalid, 400)
	}
	first := issueOutcomes(f, version, "", "invoice-beta")
	issue(f.admin, version, "", "invoice-v1", 409)
	second := issueOutcomes(f, version, first.GrantID, "invoice-v1")
	if first.Key == second.Key || first.GrantID == second.GrantID || second.Key == f.store.key {
		t.Fatal("rotation did not issue independent credentials")
	}
	issue(f.admin, version, first.GrantID, "invoice-v1", 409)
	f.send("/v1/models", second.Key, nil, 401)
	f.send("/v1/chat/completions", second.Key, chatBody(false), 401)
	f.send("/llmr/v1/plan", second.Key, chatBody(false), 401)
	f.send("/admin/outcomes", second.Key, nil, 401)
	f.send("/admin/key", second.Key, nil, 401)
	f.send("/llmr/v1/outcomes", "wrong-key", in, 401)
	f.send("/llmr/v1/outcomes", f.admin, in, 401)
	f.send("/llmr/v1/outcomes", first.Key, in, 401)
	f.send("/llmr/v1/outcomes", f.store.key, in, 403)
	rating := in
	rating.Result = "helpful"
	f.send("/llmr/v1/outcomes", second.Key, rating, 403)
	bad := in
	bad.TaskID = "another-private-task"
	f.send("/llmr/v1/outcomes", second.Key, bad, 404)
	bad = in
	bad.EvaluatorVersion = "invoice-v2"
	f.send("/llmr/v1/outcomes", second.Key, bad, 409)
	for _, id := range []string{"", " leading", "trailing ", "line\nbreak", "unicode-é", strings.Repeat("t", 257)} {
		bad = in
		bad.TaskID = id
		f.send("/llmr/v1/outcomes", second.Key, bad, 400)
	}
	bad = in
	bad.EvaluatorVersion = "invoice/v2"
	f.send("/llmr/v1/outcomes", second.Key, bad, 400)
	bad = in
	bad.Result = "private-unsupported-result"
	errBody := f.send("/llmr/v1/outcomes", second.Key, bad, 400)
	for _, secret := range []string{in.TaskID, bad.Result, first.Key, second.Key} {
		if strings.Contains(errBody, secret) {
			t.Fatal("error disclosed sensitive outcome input")
		}
	}
	if state := readOutcomes(f); state.Locked || state.Reviewed != 0 || state.Pending != 1 || len(state.Events) != 0 {
		t.Fatalf("rejected requests changed outcome evidence: %+v", state)
	}
	if ack := submitOutcome(f, second.Key, in); ack.Status != "recorded" || ack.Source != "grader" || !ack.Counted || ack.Paused {
		t.Fatalf("valid grade rejected: %+v", ack)
	}
	issue(f.admin, version, second.GrantID, "invoice-v2", 409)
	third := issueOutcomes(f, version, second.GrantID, "invoice-v1")
	f.send("/llmr/v1/outcomes", second.Key, in, 401)
	if ack := submitOutcome(f, third.Key, in); ack.Status != "duplicate" {
		t.Fatalf("rotation lost deduplication: %+v", ack)
	}
	revoke := func(grant string, code int) {
		f.send("/admin/outcomes/revoke", f.admin, object{"profile_version": version, "grant_id": grant}, code)
	}
	revoke(second.GrantID, 409)
	revoke(third.GrantID, 200)
	f.send("/llmr/v1/outcomes", third.Key, in, 401)
	issue(f.admin, version, "", "invoice-v2", 409)
	fourth := issueOutcomes(f, version, "", "invoice-v1")
	if state := readOutcomes(f); !state.Locked || state.GrantID != fourth.GrantID || state.Reviewed != 1 || state.Graded != 1 || state.Pending != 0 || len(state.Events) != 1 {
		t.Fatalf("grant lifecycle changed recorded review: %+v", state)
	}
}

func TestOutcomesRatingsRequireExplicitTaskAndDoNotGrade(t *testing.T) {
	f := setup(t, t.TempDir())
	f.send("/v1/chat/completions", f.store.key, chatBody(false), 200, "X-LLMR-Task", "private task with spaces")
	id := f.state().Receipts[0].ID
	in := OutcomeRequest{DecisionID: id, TaskID: "private task with spaces", EvaluatorVersion: "app-v1", Result: "helpful"}
	if ack := submitOutcome(f, f.store.key, in); ack.Status != "recorded" || ack.Source != "rating" || ack.Counted || ack.Paused {
		t.Fatalf("rating became a trusted review: %+v", ack)
	}
	if ack := submitOutcome(f, f.store.key, in); ack.Status != "duplicate" || ack.Counted {
		t.Fatalf("rating was not idempotent: %+v", ack)
	}
	in.Result = "unhelpful"
	f.send("/llmr/v1/outcomes", f.store.key, in, 409)
	for _, test := range []struct {
		task    string
		headers []string
	}{
		{"no-explicit-task", nil},
		{"private-session-only", []string{"X-LLMR-Session", "private-session-only"}},
		{"private-mixed-identity", []string{"X-LLMR-Session", "private-mixed-identity", "X-LLMR-Task", "private-mixed-identity"}},
	} {
		f.send("/v1/chat/completions", f.store.key, chatBody(false), 200, test.headers...)
		unavailable := in
		unavailable.DecisionID = f.state().Receipts[0].ID
		unavailable.TaskID = test.task
		f.send("/llmr/v1/outcomes", f.store.key, unavailable, 404)
	}
	state := readOutcomes(f)
	if state.Mode != "off" || state.Helpful != 1 || state.Unhelpful != 0 || state.Graded != 0 || state.Reviewed != 0 || len(state.Events) != 1 {
		t.Fatalf("unexpected rating state: %+v", state)
	}
	demo := comparisonDecode[OutcomeStatus](t, f.send("/admin/outcomes?demo=1", f.admin, nil, 200))
	if !demo.Simulation || demo.Mode != "pilot" || demo.Percent != 5 || demo.GrantID == "" || demo.Target != route.ReviewTarget {
		t.Fatalf("missing outcome demo: %+v", demo)
	}
	f.send("/admin/outcomes/issue", f.admin, object{"profile_version": demo.ProfileVersion, "grant_id": demo.GrantID, "evaluator_version": demo.EvaluatorVersion}, 409)
	if live := readOutcomes(f); live.Simulation || live.GrantID != "" || live.Helpful != state.Helpful || live.Reviewed != 0 {
		t.Fatalf("demo mutated live state: %+v", live)
	}
}

func TestOutcomesConcurrentIdempotenceAndManualReview(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	version := rolloutRead(f).Profile.Version
	in := outcomeCompletion(f, "dec_concurrent", "private-concurrent")
	manual := outcomeCompletion(f, "dec_manual", "private-manual")
	grant := issueOutcomes(f, version, "", in.EvaluatorVersion)
	const workers = 16
	var wg sync.WaitGroup
	requests := make(chan string, workers)
	start := make(chan struct{})
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req, err := http.NewRequest("POST", f.base+"/llmr/v1/outcomes", strings.NewReader(string(body)))
			if err != nil {
				requests <- err.Error()
				return
			}
			req.Header.Set("Authorization", "Bearer "+grant.Key)
			req.Header.Set("Content-Type", "application/json")
			res, err := f.c.Do(req)
			if err != nil {
				requests <- err.Error()
				return
			}
			defer res.Body.Close()
			b, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != 200 {
				requests <- fmt.Sprintf("HTTP %d: %s", res.StatusCode, b)
				return
			}
			requests <- string(b)
		}()
	}
	close(start)
	wg.Wait()
	close(requests)
	recorded := 0
	for raw := range requests {
		ack := comparisonDecode[OutcomeAck](t, raw)
		if ack.Status == "recorded" {
			recorded++
		} else if ack.Status != "duplicate" {
			t.Fatalf("unexpected concurrent acknowledgement: %+v", ack)
		}
	}
	if recorded != 1 {
		t.Fatalf("recorded %d concurrent submissions", recorded)
	}
	f.send("/admin/tests/feedback", f.admin, object{"id": in.DecisionID, "correct": true}, 409)
	f.send("/admin/tests/feedback", f.admin, object{"id": manual.DecisionID, "correct": true}, 200)
	f.send("/llmr/v1/outcomes", grant.Key, manual, 409)
	state := readOutcomes(f)
	if state.Pending != 0 || state.Graded != 1 || state.Reviewed != 2 || len(state.Events) != 2 {
		t.Fatalf("manual and grader evidence overlapped: %+v", state)
	}
	manual.Result = "incorrect"
	if ack := submitOutcome(f, grant.Key, manual); ack.Status != "corrected" || ack.Counted || !ack.Paused {
		t.Fatalf("negative correction after manual approval failed: %+v", ack)
	}
	if state := readOutcomes(f); state.Mode != "paused" || state.Reviewed != 1 || state.Graded != 1 {
		t.Fatalf("manual correction failed to pause and retract approval: %+v", state)
	}
	if view := rolloutRead(f); view.Gate.Ready || view.Stages[0].Reviewed != 1 {
		t.Fatalf("incorrect trusted result bypassed safety gate: %+v", view)
	}
	if ack := submitOutcome(f, grant.Key, manual); ack.Status != "duplicate" || !ack.Paused {
		t.Fatalf("repeating the negative correction was not idempotent: %+v", ack)
	}
	in.Result = "incorrect"
	f.send("/llmr/v1/outcomes", grant.Key, in, 409)
}

func TestOutcomesSamplePersistenceAndPreviousStageCorrection(t *testing.T) {
	dir := t.TempDir()
	f := rolloutFixture(t, dir)
	version := rolloutRead(f).Profile.Version
	grant := issueOutcomes(f, version, "", "invoice-v1")
	sample := make([]OutcomeRequest, route.ReviewTarget)
	for i := range sample {
		sample[i] = outcomeCompletion(f, fmt.Sprintf("dec_sample_%d", i), fmt.Sprintf("private-sample-%d", i))
	}
	later := outcomeCompletion(f, "dec_outside_sample", "private-outside-sample")
	if ack := submitOutcome(f, grant.Key, later); ack.Status != "recorded" || ack.Counted {
		t.Fatalf("post-sample grade entered the sample: %+v", ack)
	}
	if ack := submitOutcome(f, grant.Key, sample[0]); !ack.Counted {
		t.Fatal("first sample did not count")
	}
	rating := sample[0]
	rating.Result, rating.EvaluatorVersion = "unhelpful", "app-v1"
	submitOutcome(f, f.store.key, rating)
	if state := readOutcomes(f); state.Pending != route.ReviewTarget-1 || state.Reviewed != 1 || state.Graded != 1 || state.Unhelpful != 1 {
		t.Fatalf("incorrect sample tally: %+v", state)
	}
	for _, path := range []string{"/admin/outcomes", "/admin/state", "/admin/rollout"} {
		raw := f.send(path, f.admin, nil, 200)
		if strings.Contains(raw, "private-sample-") || strings.Contains(raw, grant.Key) {
			t.Fatalf("%s leaked private task IDs or a grader key", path)
		}
	}
	f.send("/admin/clear", f.admin, object{}, 200)
	f.close()
	f.close = nil
	raw, err := os.ReadFile(filepath.Join(dir, "gateway.sqlite"))
	if err != nil || strings.Contains(string(raw), grant.Key) || strings.Contains(string(raw), "private-sample-") || strings.Contains(string(raw), "private-outside-sample") {
		t.Fatal("outcome storage contains sensitive data, or could not be inspected", err)
	}
	f = setup(t, dir)
	if state := readOutcomes(f); state.GrantID != grant.GrantID || !state.Locked || state.Reviewed != 1 || state.Pending != route.ReviewTarget-1 || state.Unhelpful != 0 {
		t.Fatalf("Activity cleanup or restart lost durable sample evidence: %+v", state)
	}
	if len(f.state().Receipts) != 0 {
		t.Fatal("Activity was not cleared")
	}
	if ack := submitOutcome(f, grant.Key, sample[0]); ack.Status != "duplicate" {
		t.Fatalf("clearing Activity lost a sample verdict: %+v", ack)
	}
	f.send("/llmr/v1/outcomes", f.store.key, rating, 404)
	for _, req := range sample[1:] {
		if ack := submitOutcome(f, grant.Key, req); !ack.Counted {
			t.Fatal("a preselected sample was dropped by Activity cleanup")
		}
	}
	if state := readOutcomes(f); state.Pending != 0 || state.Reviewed != route.ReviewTarget || state.Graded != route.ReviewTarget || state.Percent != 1 {
		t.Fatalf("grades did not satisfy exactly the sample: %+v", state)
	}
	f.send("/admin/rollout/advance", f.admin, object{"version": version, "from": 1, "to": 5}, 409)
	// Age the timestamps only. The sample and review counts above are real
	// effects of the HTTP outcome API.
	f.store.mu.Lock()
	mature := time.Now().UTC().Add(-route.ReviewDelay - time.Hour)
	stage := &f.store.progress.Stages[0]
	stage.Started, stage.LastSample = mature.Add(-time.Hour), &mature
	f.store.mu.Unlock()
	f.send("/admin/rollout/advance", f.admin, object{"version": version, "from": 1, "to": 5}, 200)
	if state := readOutcomes(f); state.Percent != 5 || state.Reviewed != 0 || state.Graded != 0 || state.Pending != 0 {
		t.Fatalf("outcomes crossed stage boundaries: %+v", state)
	}
	negative := sample[0]
	negative.Result = "incorrect"
	if ack := submitOutcome(f, grant.Key, negative); ack.Status != "corrected" || !ack.Paused {
		t.Fatalf("late correction did not pause the current rollout: %+v", ack)
	}
	view := rolloutRead(f)
	if view.Profile.Mode != "paused" || view.Stages[0].Reviewed != route.ReviewTarget-1 || view.Stages[1].Reviewed != 0 || view.Gate.Ready {
		t.Fatalf("late error did not retract the original stage approval: %+v", view)
	}
	f.send("/admin/outcomes/issue", f.admin, object{"profile_version": version, "grant_id": grant.GrantID, "evaluator_version": "invoice-v1"}, 409)
}

func TestOutcomesMissingOrInapplicableEvidence(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	version := rolloutRead(f).Profile.Version
	grant := issueOutcomes(f, version, "", "invoice-v1")
	for _, rec := range []Receipt{
		{ID: "dec_not_candidate", Status: "completed", PilotCandidate: false, Experiment: version, TaggedTask: true},
		{ID: "dec_legacy", Status: "completed", PilotCandidate: true, Experiment: version},
		{ID: "dec_interrupted", Status: "interrupted", PilotCandidate: true, Experiment: version, TaggedTask: true},
		{ID: "dec_stale", Status: "completed", PilotCandidate: true, Experiment: "previous-profile", TaggedTask: true},
	} {
		rec.At, rec.Model, rec.Protocol, rec.Workload = time.Now().UTC(), "alt", "chat", "invoice"
		rec.PilotPercent, rec.Session = 1, f.jobs.digest("session", []byte("private-evidence"))
		if err := f.store.record(rec); err != nil {
			t.Fatal(err)
		}
	}
	for _, decision := range []string{"dec_legacy", "dec_interrupted", "dec_missing"} {
		f.send("/llmr/v1/outcomes", grant.Key, OutcomeRequest{DecisionID: decision, TaskID: "private-evidence", EvaluatorVersion: "invoice-v1", Result: "correct"}, 404)
	}
	for _, decision := range []string{"dec_not_candidate", "dec_stale"} {
		in := OutcomeRequest{DecisionID: decision, TaskID: "private-evidence", EvaluatorVersion: "invoice-v1", Result: "incorrect"}
		// Neither a reference completion nor another activation can supply
		// challenger evidence. Its apparent error must never pause this pilot.
		f.send("/llmr/v1/outcomes", grant.Key, in, 404)
	}
	if state := readOutcomes(f); state.Mode != "pilot" || state.Locked || state.Reviewed != 0 || state.Pending != 0 || len(state.Events) != 0 {
		t.Fatalf("invalid evidence affected the active pilot: %+v", state)
	}
	f.send("/admin/rollout/stop", f.admin, object{"version": version}, 200)
	f.send("/llmr/v1/outcomes", grant.Key, OutcomeRequest{DecisionID: "dec_stale", TaskID: "private-evidence", EvaluatorVersion: "invoice-v1", Result: "correct"}, 401)
	if state := readOutcomes(f); state.Mode != "off" || state.GrantID != "" || state.Locked {
		t.Fatalf("stopped activation retained grading authority: %+v", state)
	}
}

func TestOutcomesRejectExpiredOrInvalidHoldout(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired_%v", expired), func(t *testing.T) {
			f := rolloutFixture(t, t.TempDir())
			version := rolloutRead(f).Profile.Version
			grant := issueOutcomes(f, version, "", "invoice-v1")
			in := outcomeCompletion(f, "dec_holdout", "private-holdout")
			if expired {
				f.store.mu.Lock()
				p := *f.store.cfg.Experiment
				p.Expires = time.Now().UTC().Add(-time.Second)
				f.store.cfg.Experiment = &p
				f.store.mu.Unlock()
			} else if _, err := f.store.db.Exec("DELETE FROM approved_models WHERE run=?", "run_rollout_fixture"); err != nil {
				t.Fatal(err)
			}
			f.send("/admin/outcomes/issue", f.admin, object{"profile_version": version, "grant_id": grant.GrantID, "evaluator_version": "invoice-v1"}, 409)
			f.send("/llmr/v1/outcomes", grant.Key, in, 409)
			if state := readOutcomes(f); state.Mode != "paused" || state.Reviewed != 0 || state.Graded != 0 || len(state.Events) != 0 {
				t.Fatalf("unqualified profile accepted trusted evidence: %+v", state)
			}
		})
	}
}
