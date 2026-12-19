package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/eval/extract"
	"llmr.local/eval/pilot"
	"llmr.local/pkg/route"
)

func waitForComparison(t *testing.T, f *fixture, id string) Report {
	t.Helper()
	for end := time.Now().Add(100 * time.Second); time.Now().Before(end); {
		runs, e := f.lab.recent()
		if e != nil {
			t.Fatal(e)
		}
		if len(runs) > 0 && runs[0].ID == id && runs[0].Status != "running" {
			report, err := f.lab.report(id)
			if err != nil {
				t.Fatal(err)
			}
			return report
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for comparison")
	return Report{}
}

// Synthetic controls solely for testing the statistical gate and serving path.
// They are generated in a disposable project and never seed user evidence.
func TestInvoiceProfileFromHoldoutThroughRollback(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	const n = 460
	expected := map[string]string{}
	req := comparisonRequest()
	req.Suite = "holdout"
	req.Independent = true
	for i := 0; i < n; i++ {
		doc := fmt.Sprintf("Example supplier %d, bill RX-%d dated 2026-01-15. Total in USD cents %d.", i, i, i+10)
		answer := fmt.Sprintf(`{"invoice_number":"RX-%d","invoice_date":"2026-01-15","currency":"USD","total_minor":%d}`, i, i+10)
		expected[pilot.InvoicePrompt(doc)] = answer
		req.Cases = append(req.Cases, pilot.Case{Group: fmt.Sprintf("independent-%d", i), Document: doc, Answer: json.RawMessage(answer)})
	}
	var refHits, altHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model    string
			Messages []struct{ Content string }
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Messages) != 1 {
			t.Error("bad request")
			w.WriteHeader(400)
			return
		}
		text := in.Messages[0].Content
		if text == VerifyMessage {
			writeComparisonStream(w, "ready")
			return
		}
		if in.Model == "ref" {
			refHits.Add(1)
		} else if in.Model == "alt" {
			altHits.Add(1)
		} else {
			t.Error("unexpected model")
		}
		if result, ok := expected[text]; ok {
			writeComparisonStream(w, result)
			return
		}
		writeComparisonStream(w, extract.Tasks()[0].Example)
	}))
	defer server.Close()
	const keyEnv = "LLMR_PROVIDER_HOLDOUT_KEY"
	t.Setenv(keyEnv, "test-credential")
	for i, model := range []string{"ref", "alt"} {
		price := []float64{4, 1}[i]
		id := verifiedComparisonModel(f, ModelInput{Model: model, BaseURL: server.URL + "/v1", Kind: "custom", KeyEnv: keyEnv, InputRate: &price, OutputRate: &price})
		req.IDs = append(req.IDs, id)
	}
	f.send("/admin/pin", f.admin, object{"id": req.IDs[0]}, 200)
	q := comparisonQuote(f, req)
	repeated := comparisonQuote(f, req)
	if q.Calls != 2*n || altHits.Load() != 0 || refHits.Load() != 0 {
		t.Fatal("preview had side effects")
	}
	run := comparisonStart(f, q)
	report := waitForComparison(t, f, run.ID)
	if !report.Eligible || report.Done != 2*n || refHits.Load() != n || altHits.Load() != n {
		t.Fatalf("missed holdout gate %+v %s %d", report.Scores, report.Detail, report.Done)
	}
	b, _ := json.Marshal(report)
	if strings.Contains(string(b), "independent-") || strings.Contains(string(b), "Example supplier") || strings.Contains(string(b), "RX-") {
		t.Fatal("private data in report")
	}
	f.send("/admin/tests/run", f.admin, object{"token": repeated.Token}, 409)
	f.send("/admin/tests/preview", f.admin, req, 400)
	if f.state().Experiment != nil {
		t.Fatal("automatic deployment without approval")
	}
	set := func(mode string, code int) {
		f.send("/admin/tests/profile", f.admin, object{"id": run.ID, "mode": mode}, code)
	}
	set("pilot", 409)
	t.Setenv(keyEnv, "rotated")
	set("shadow", 409)
	t.Setenv(keyEnv, "test-credential")
	set("shadow", 200)
	set("pilot", 409)
	version := f.state().Experiment.Version
	if p := f.state().Experiment; p.Estimate <= 0 || p.Example != extract.Tasks()[0].Messages[0].Content || p.Origin == "" {
		t.Fatal("the shadow preview must disclose a paid reference even without a session budget")
	}
	task := func(chosen bool, seed string) string {
		for i := 0; i < 5000; i++ {
			key := fmt.Sprintf("%s-%d", seed, i)
			if route.Cohort(version, f.jobs.digest("session", []byte(key)), 1) == chosen {
				return key
			}
		}
		t.Fatal("could not find cohort")
		return ""
	}
	body := object{"model": "auto", "stream": true, "messages": []object{{"role": "user", "content": pilot.InvoicePrompt("New document for serving.")}}, "stream_options": object{"include_usage": true}, "max_tokens": comparisonLimit}
	send := func(path, id string, req object, code int) string {
		return f.send(path, f.store.key, req, code, "X-LLMR-Workload", "invoice", "X-LLMR-Task", id)
	}
	preview := send("/llmr/v1/plan", "forecast", body, 200)
	if !strings.Contains(preview, `"shadow":"alt"`) || altHits.Load() != n || refHits.Load() != n {
		t.Fatal("preview sent a prompt or lacked forecast", preview)
	}
	f.send("/admin/tests/sample", f.admin, object{"version": "stale"}, 409)
	f.send("/admin/tests/sample", f.admin, object{"version": version}, 200)
	if altHits.Load() != n || refHits.Load() != n+1 || f.state().Experiment.ShadowCount != 1 {
		t.Fatal("shadow was not reference only")
	}
	set("pilot", 200)
	f.close()
	f.close = nil
	f = setup(t, dir)
	if f.state().Experiment.Mode != "pilot" {
		t.Fatal("approved profile did not survive restart")
	}
	send("/v1/chat/completions", task(false, "outside"), body, 200)
	special := task(true, "selected")
	if raw := send("/llmr/v1/plan", special, body, 200); !strings.Contains(raw, `"model":"alt"`) {
		t.Fatal("bad pilot preview", raw)
	}
	body["temperature"] = 0.2
	send("/v1/chat/completions", task(true, "extension"), body, 200)
	delete(body, "temperature")
	if refHits.Load() != n+3 || altHits.Load() != n {
		t.Fatal("out-of-scope request was moved")
	}
	payload, _ := json.Marshal(body)
	check, _ := http.NewRequest("POST", f.base+"/v1/chat/completions", strings.NewReader(string(payload)))
	check.Header.Set("Authorization", "Bearer "+f.store.key)
	check.Header.Set("Content-Type", "application/json")
	check.Header.Set("X-LLMR-Workload", "invoice")
	check.Header.Set("X-LLMR-Task", special)
	response, err := f.c.Do(check)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := io.ReadAll(response.Body)
	response.Body.Close()
	decision := response.Header.Get("X-LLMR-Decision-ID")
	expectedAnswer, _ := json.Marshal(extract.Tasks()[0].Example)
	if err != nil || response.StatusCode != 200 || decision == "" || response.Header.Get("X-LLMR-Review") != "challenger" ||
		!strings.Contains(string(stream), string(expectedAnswer)) || !strings.Contains(string(stream), "[DONE]") {
		t.Fatal("missing tagged challenger answer or decision headers")
	}
	send("/v1/chat/completions", special, body, 409)
	if altHits.Load() != n+1 {
		t.Fatal("pilot routing was not exactly one request")
	}
	if p := f.state().Experiment; p.Served != 1 || p.Measured <= 0 || p.Mode != "pilot" {
		t.Fatal("missing pilot usage or early pause", p)
	}
	grant := issueOutcomes(f, version, "", "invoice-v1")
	// A personal rating and an independent review can coexist on the same
	// real streamed response. Only the latter qualifies as stage evidence.
	rating := OutcomeRequest{DecisionID: decision, TaskID: special, EvaluatorVersion: "app-v1", Result: "unhelpful"}
	if ack := submitOutcome(f, f.store.key, rating); ack.Counted || ack.Paused {
		t.Fatal("personal feedback changed the rollout")
	}
	// Exercise real admission and settlement at every stage with the same
	// qualified deployment pair. Only the timestamps are aged in the fixture.
	for _, percent := range []int{1, 5, 25, 100} {
		view := rolloutRead(f)
		if view.Profile.Percent != percent || view.Profile.Version != version || view.Profile.CandidateOrigin != report.Models[1].Origin {
			t.Fatal("unexpected stage")
		}
		count := route.ReviewTarget
		if percent == 100 {
			count = 1
		}
		start := view.Stages[len(view.Stages)-1].Completed
		sent := start
		for serial := 0; sent < count && serial < 100000; serial++ {
			id := fmt.Sprintf("stage-%d-%d", percent, serial)
			digest := f.jobs.digest("session", []byte(id))
			if !route.Cohort(version, digest, percent) {
				continue
			}
			if sent == start {
				raw := send("/llmr/v1/plan", id, body, 200)
				if !strings.Contains(raw, fmt.Sprintf(`"pilot_percent":%d`, percent)) || !strings.Contains(raw, `"model":"alt"`) {
					t.Fatal(raw)
				}
				f.send("/v1/chat/completions", f.store.key, body, 400, "X-LLMR-Workload", "invoice", "X-LLMR-Task", id, "X-LLMR-Expected-Percent", "0")
			}
			send("/v1/chat/completions", id, body, 200)
			sent++
		}
		view = rolloutRead(f)
		if sent != count || len(view.Reviews) != count || view.InFlight != 0 || view.Gate.Ready {
			t.Fatalf("invalid stage %d, %d reviews pending", percent, len(view.Reviews))
		}
		if percent == 100 {
			break
		}
		for i, v := range view.Reviews {
			review := object{"id": v.ID, "correct": true}
			if v.ID == decision {
				grade := OutcomeRequest{DecisionID: decision, TaskID: special, EvaluatorVersion: "invoice-v1", Result: "correct"}
				if ack := submitOutcome(f, grant.Key, grade); !ack.Counted || ack.Paused {
					t.Fatal("trusted review did not count")
				}
				f.send("/admin/tests/feedback", f.admin, review, 409)
				continue
			}
			f.send("/admin/tests/feedback", f.admin, review, 200)
			if i == 0 {
				f.send("/admin/tests/feedback", f.admin, review, 409)
			}
		}
		view = rolloutRead(f)
		expectedGraded := 0
		if percent == 1 {
			expectedGraded = 1
		}
		if outcomes := readOutcomes(f); outcomes.Reviewed != route.ReviewTarget || outcomes.Graded != expectedGraded || outcomes.Unhelpful != 1 || outcomes.Pending != 0 {
			t.Fatal("mixed evidence was counted incorrectly")
		}
		if view.Gate.Ready || view.Gate.ReadyAt == nil || len(view.Reviews) > 0 || view.Gate.Remaining != 0 {
			t.Fatal("missing delayed review gate", view.Gate)
		}
		advance := object{"version": version, "from": percent, "to": route.NextPercent(percent)}
		f.send("/admin/rollout/advance", f.admin, advance, 409)
		f.store.mu.Lock()
		stage := &f.store.progress.Stages[len(view.Stages)-1]
		ready := time.Now().UTC().Add(-route.ReviewDelay - time.Hour)
		stage.Started = ready.Add(-time.Hour)
		stage.LastSample = &ready
		f.store.mu.Unlock()
		f.send("/admin/rollout/advance", f.admin, advance, 200)
		f.send("/admin/rollout/advance", f.admin, advance, 409)
	}
	// The original sample's corrected verdict must still halt the 100% stage.
	f.send("/admin/tests/feedback", f.admin, object{"id": decision, "correct": false}, 200)
	if rec := f.state().Receipts; !hasNegativeReview(rec, decision) {
		t.Fatal("review was not saved")
	}
	if f.state().Experiment.Mode != "paused" || rolloutRead(f).Stages[0].Reviewed != route.ReviewTarget-1 {
		t.Fatal("late correction did not invalidate the original review and stop the pilot")
	}
	send("/v1/chat/completions", task(true, "paused"), body, 200)
	set("off", 200)
	f.send("/llmr/v1/outcomes", grant.Key, rating, 401)
	if state := readOutcomes(f); state.Reviewed != 0 || state.GrantID != "" || len(state.Events) != 1 || state.Events[0].Source != "rating" {
		t.Fatal("stop did not isolate rollout and app feedback")
	}
	var bound int
	if err := f.store.db.QueryRow("SELECT COUNT(*) FROM sample_outcomes").Scan(&bound); err != nil || bound != 0 {
		t.Fatal("sample bindings survived stop", err)
	}
	set("shadow", 409)
	if f.state().Experiment != nil || refHits.Load() != n+4 || altHits.Load() != n+3*route.ReviewTarget+1 {
		t.Fatal("rollback did not restore the pin")
	}
}

func hasNegativeReview(receipts []Receipt, id string) bool {
	for _, rec := range receipts {
		if rec.ID == id {
			return rec.Reviewed != nil && !*rec.Reviewed
		}
	}
	return false
}
