package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOutcomesResponsesAndStrictEnvelope(t *testing.T) {
	f := setup(t, t.TempDir())
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-LLMR-Task") != "" {
			t.Error("task identity escaped to provider")
		}
		returnResponse(w, "resp_outcome", "native", true)
	}))
	defer server.Close()
	addResponseModel(t, f, server.URL, "native", nil)
	const task = "private-response"
	f.send("/v1/responses", f.store.key, responseBody("Hello", 0), 200, "X-LLMR-Task", task)
	rec := f.state().Receipts[0]
	if !rec.TaggedTask || rec.Status != "completed" {
		t.Fatal("missing tagged response")
	}
	envelope := `{"decision_id":"` + rec.ID + `","task_id":"private-response","evaluator_version":"ui-v1","result":"helpful"`
	for _, body := range []string{envelope + `,"result":"unhelpful"}`, envelope + `,"note":"private input"}`, envelope + "}{}", envelope + `,"task_id":"private-response"}`, envelope + "}" + strings.Repeat(" ", 4096)} {
		req, err := http.NewRequest("POST", f.base+"/llmr/v1/outcomes", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+f.store.key)
		res, err := f.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatal("ambiguous or oversized submission accepted", res.StatusCode)
		}
	}
	in := OutcomeRequest{DecisionID: rec.ID, TaskID: task, Result: "helpful", EvaluatorVersion: "ui-v1"}
	if ack := submitOutcome(f, f.store.key, in); ack.Status != "recorded" || ack.Counted {
		t.Fatal(ack)
	}
	if calls.Load() != 1 || readOutcomes(f).Helpful != 1 {
		t.Fatal("unexpected inference or rating count")
	}
}

func TestOutcomesLegacySampleRemainsManual(t *testing.T) {
	f := rolloutFixture(t, t.TempDir())
	grant := issueOutcomes(f, rolloutRead(f).Profile.Version, "", "invoice-v1")
	one := outcomeCompletion(f, "dec_legacy_sample", "private-legacy")
	// Simulate an unreviewed sample from a version without tagged bindings.
	f.send("/admin/clear", f.admin, object{}, 200)
	if _, err := f.store.db.Exec("DELETE FROM sample_outcomes"); err != nil {
		t.Fatal(err)
	}
	f.send("/llmr/v1/outcomes", grant.Key, one, 404)
	f.send("/admin/tests/feedback", f.admin, object{"id": one.DecisionID, "correct": true}, 200)
	if state := readOutcomes(f); state.Reviewed != 1 || state.Graded != 0 || state.Locked {
		t.Fatal("legacy reviews lost their manual path")
	}
}
