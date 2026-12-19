package gateway

import (
	"net/http"
	"testing"
	"time"

	"llmr.local/eval/extract"
)

func TestQuotaChangedBetweenPreviewAndApproval(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
	q := comparisonQuote(f, comparisonRequest(ref, alt))
	now := time.Now().UTC()
	h := http.Header{}
	h.Set("X-RateLimit-Remaining-Tokens", "9000")
	h.Set("X-RateLimit-Reset-Tokens", "2m")
	f.quotas.observe(alt, q.Models[1].Revision, 200, h, now)
	f.send("/admin/tests/run", f.admin, object{"token": q.Token}, 429)
	if u.dispatch.Load() != 0 {
		t.Fatal("quota should have blocked the entire batch")
	}
	entries := f.state().Quotas
	if len(entries) != 1 || entries[0].Tokens == nil || *entries[0].Tokens != 9000 || entries[0].ResetAt == nil || !entries[0].ResetAt.Equal(now.Add(2*time.Minute)) {
		t.Fatal("wrong token window", entries)
	}
	if err := f.quotas.check(alt, q.Models[1].Revision, 4100, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := f.quotas.check(alt, q.Models[1].Revision, 5000, 1, false); err == nil {
		t.Fatal("capacity not debited")
	}
	if err := f.quotas.check(alt, "new-revision", 5000, 1, false); err != nil {
		t.Fatal("obsolete quota applied")
	}
}

func TestInterruptedComparisonRetainsHoldAndNeverResumes(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	r := Run{ID: "interrupted-screen", Status: "running", Held: 1.5, TestPlan: TestPlan{Suite: "screen", Calls: 56}}
	if err := f.lab.reserve(r, &batch{}, ""); err != nil {
		t.Fatal(err)
	}
	f.close()
	f.close = nil
	f = setup(t, dir)
	got, err := f.lab.report(r.ID)
	if err != nil || got.Status != "interrupted" || got.Held != 1.5 || got.Cost != nil || got.Done != 0 || got.Eligible || got.Finished == nil {
		t.Fatal("lost crash state", err, got)
	}
}

func TestPilotPausesOnLiveGuardrail(t *testing.T) {
	for _, failure := range []string{"invalid output", "missed deadline", "unknown usage", "spend drift", "wrong sample"} {
		t.Run(failure, func(t *testing.T) {
			f := setup(t, t.TempDir())
			u := newComparisonUpstream(t)
			ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
			alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
			f.send("/admin/pin", f.admin, object{"id": ref}, 200)
			first, _ := f.selectFor("", ref)
			second, _ := f.selectFor("", alt)
			p := &PilotProfile{Version: "control", RunID: "guardrail", Reference: ref, Candidate: alt, ReferenceRevision: first.model.Revision, CandidateRevision: second.model.Revision, Expires: time.Now().Add(time.Hour), Mode: "pilot", Percent: 1, First: 100, Total: 500, Limit: 256, Baseline: .001}
			cost := .0002
			rec := Receipt{Status: "completed", Cost: &cost, FirstMS: 50, TotalMS: 250, Output: 40, Input: 17}
			answer := extract.Tasks()[0].Example
			selected := second
			switch failure {
			case "invalid output":
				answer = "{}"
			case "missed deadline":
				rec.FirstMS = 105
			case "unknown usage":
				rec.Cost = nil
			case "spend drift":
				p.Served = 9
				p.Measured = .009
				cost = .002
			case "wrong sample":
				p.Mode = "shadow"
				selected = first
				answer = extract.Tasks()[1].Example
			}
			f.store.cfg.Experiment = p
			selected.pilot = p
			audit := &gradeSink{}
			audit.text.WriteString(answer)
			f.observePilot(selected, rec, audit, failure == "wrong sample", 2000, "stop")
			state := f.state().Experiment
			if state.Mode != "paused" || state.Reason == "" || state.Percent != 0 {
				t.Fatal("profile did not pause", state)
			}
			var frozen bool
			if err := f.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM frozen_runs WHERE run=?)", p.RunID).Scan(&frozen); err != nil || !frozen {
				t.Fatal("missing freeze", err)
			}
		})
	}
}
