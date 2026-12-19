package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	evalfixture "llmr.local/eval/fixture"
	"llmr.local/eval/pilot"
)

const (
	comparisonReference = "fixture-reference"
	comparisonCandidate = "fixture-candidate"
	comparisonLimit     = 256
)

type comparisonUpstream struct {
	url      string
	dispatch atomic.Int32
	probes   atomic.Int32
	mode     atomic.Int32
	entered  chan struct{}
	tasks    []evalfixture.Task
}

func newComparisonUpstream(t *testing.T) *comparisonUpstream {
	t.Helper()
	tasks, err := pilot.Tasks("screen", nil)
	if err != nil || len(tasks) != 28 {
		t.Fatalf("unexpected screen: %d tasks, %v", len(tasks), err)
	}
	u := &comparisonUpstream{entered: make(chan struct{}, 1), tasks: tasks}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string                `json:"model"`
			Messages []evalfixture.Message `json:"messages"`
			Stream   bool                  `json:"stream"`
			Limit    int                   `json:"max_tokens"`
			Options  struct {
				Usage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || r.URL.Path != "/v1/chat/completions" || !request.Stream || !request.Options.Usage {
			t.Error("invalid upstream request or unexpected grading metadata")
			http.Error(w, "invalid fixture request", 400)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+comparisonCredential(request.Model) || r.Header.Get("Cookie") != "" {
			t.Error("wrong provider credential or forwarded gateway session")
			http.Error(w, "invalid fixture credential", 401)
			return
		}
		if reflect.DeepEqual(request.Messages, []evalfixture.Message{{Role: "user", Content: VerifyMessage}}) {
			u.probes.Add(1)
			writeComparisonStream(w, "ready")
			return
		}
		// Match only the exact public fixture messages. No hidden answer,
		// grader, group, or gateway credentials may reach the provider.
		for i, task := range u.tasks {
			if !reflect.DeepEqual(request.Messages, task.Messages) {
				continue
			}
			u.dispatch.Add(1)
			if request.Limit != comparisonLimit || request.Model != comparisonReference && request.Model != comparisonCandidate {
				t.Error("unapproved comparison model or generation limit")
				http.Error(w, "invalid fixture limit", 400)
				return
			}
			switch u.mode.Load() {
			case 1:
				w.Header().Set("Retry-After", "60")
				w.Header().Set("X-RateLimit-Remaining-Requests", "0")
				w.Header().Set("X-RateLimit-Reset-Requests", "60")
				http.Error(w, "comparison-private-provider-error", 429)
				return
			case 2:
				select {
				case u.entered <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-time.After(8 * time.Second):
					t.Error("canceled comparison did not close upstream request")
				}
				return
			}
			answer := task.Example
			if i == 0 && request.Model == comparisonCandidate {
				answer = task.Wrong
			}
			writeComparisonStream(w, answer)
			return
		}
		t.Error("unexpected task messages sent upstream")
		http.Error(w, "unrecognized fixture", 400)
	}))
	t.Cleanup(server.Close)
	u.url = server.URL + "/v1"
	return u
}

func comparisonCredential(model string) string { return "comparison-private-key-" + model }

func writeComparisonStream(w http.ResponseWriter, answer string) {
	w.Header().Set("Content-Type", "text/event-stream")
	data, _ := json.Marshal(object{"choices": []object{{"index": 0, "delta": object{"content": answer}, "finish_reason": "stop"}}})
	fmt.Fprintf(w, "data: %s\n\n", data)
	io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":13,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n")
}

func comparisonInput(u *comparisonUpstream, model string, priced bool) ModelInput {
	secret := comparisonCredential(model)
	in := ModelInput{Model: model, Kind: "custom", BaseURL: u.url, Secret: &secret}
	if priced {
		input, output := 10.0, 20.0
		if model == comparisonCandidate {
			input, output = 2, 5
		}
		in.InputRate, in.OutputRate = &input, &output
	}
	return in
}

func verifiedComparisonModel(f *fixture, in ModelInput) string {
	f.t.Helper()
	id := f.add(in)
	f.send("/admin/verify", f.admin, object{"id": id}, 200)
	return id
}

func comparisonRequest(ids ...string) TestRequest {
	cap := 25.0
	return TestRequest{Suite: "screen", IDs: ids, Cap: &cap, First: 3000, Total: 8000, Limit: comparisonLimit}
}

func comparisonDecode[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("invalid comparison response: %v", err)
	}
	return v
}

func comparisonQuote(f *fixture, req TestRequest) Quote {
	f.t.Helper()
	return comparisonDecode[Quote](f.t, f.send("/admin/tests/preview", f.admin, req, 200))
}

func comparisonStart(f *fixture, q Quote) Run {
	f.t.Helper()
	if q.Token == "" || !q.WithinCap {
		f.t.Fatal("comparison did not receive a valid preview")
	}
	return comparisonDecode[Run](f.t, f.send("/admin/tests/run", f.admin, object{"token": q.Token}, 200))
}

func comparisonWait(f *fixture, runID string) (Report, string) {
	f.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		raw := f.send("/admin/tests/report?id="+runID, f.admin, nil, 200)
		r := comparisonDecode[Report](f.t, raw)
		if r.Status != "running" {
			return r, raw
		}
		time.Sleep(15 * time.Millisecond)
	}
	f.t.Fatal("comparison failed to finish")
	return Report{}, ""
}

func TestComparisonDemoAndAdminBoundary(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	req := TestRequest{Suite: "demo"}
	f.send("/admin/tests", f.store.key, nil, 401)
	f.send("/admin/tests/preview", "", req, 401)
	f.send("/admin/tests/preview", f.store.key, req, 401)
	q := comparisonQuote(f, req)
	if q.Calls != 56 || len(q.Tasks) != 28 || q.Ceiling != 0 {
		t.Fatalf("unexpected demo quote: %d calls, %d tasks, $%f", q.Calls, len(q.Tasks), q.Ceiling)
	}
	f.send("/admin/tests/run", f.store.key, object{"token": q.Token}, 401)
	run := comparisonStart(f, q)
	f.send("/admin/tests/report?id="+run.ID, f.store.key, nil, 401)
	r, _ := comparisonWait(f, run.ID)
	if r.Status != "complete" || r.Eligible || r.Done != 56 || len(r.Rows) != 56 || r.Cost == nil || *r.Cost != 0 || r.Held != 0 || u.dispatch.Load() != 0 || u.probes.Load() != 1 || f.state().Pinned != "demo" {
		t.Fatalf("invalid demo summary: status=%s eligible=%v done=%d rows=%d held=%f dispatch=%d", r.Status, r.Eligible, r.Done, len(r.Rows), r.Held, u.dispatch.Load())
	}
	for _, score := range r.Scores {
		if score.Eligible {
			t.Fatalf("demo score qualified: %+v", score)
		}
	}
	f.send("/admin/tests/run", f.admin, object{"token": q.Token}, 409)
}

func TestComparisonMatchedScreenAndRedaction(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
	f.send("/admin/pin", f.admin, object{"id": ref}, 200)
	req := comparisonRequest(ref, alt)
	q := comparisonQuote(f, req)
	if q.Calls != 56 || len(q.Tasks) != len(u.tasks) || len(q.Models) != 2 || q.Models[0].ID != ref || q.Ceiling <= 0 || u.dispatch.Load() != 0 {
		t.Fatal("preview did not expose the expected matched, bounded work")
	}
	for i, task := range q.Tasks {
		if task.ID != u.tasks[i].ID || !reflect.DeepEqual(task.Messages, u.tasks[i].Messages) {
			t.Fatalf("preview task %d differs from the actual public fixture", i)
		}
	}
	run := comparisonStart(f, q)
	r, raw := comparisonWait(f, run.ID)
	if r.Status != "complete" || r.Eligible || len(r.Rows) != 56 || r.Done != 56 || r.Held != 0 || u.dispatch.Load() != 56 || u.probes.Load() != 2 || r.Cost == nil || f.state().Pinned != ref {
		t.Fatalf("unexpected screen status=%s detail=%s rows=%d dispatched=%d", r.Status, r.Detail, len(r.Rows), u.dispatch.Load())
	}
	const refCost, altCost = .000230, .000051
	if math.Abs(*r.Cost-28*(refCost+altCost)) > 1e-12 {
		t.Fatalf("unexpected full comparison cost: %.12f", *r.Cost)
	}
	seen := map[[2]string]bool{}
	for _, row := range r.Rows {
		key := [2]string{row.Task, row.ID}
		if seen[key] || row.CostUSD == nil || !row.OnTime || row.TotalMS < row.FirstMS || row.FirstMS <= 0 {
			t.Fatalf("invalid matched row: %+v", row)
		}
		seen[key] = true
		wantCost := refCost
		if row.ID == alt {
			wantCost = altCost
		}
		wantCorrect := row.ID != alt || row.Task != u.tasks[0].ID
		if row.Correct != wantCorrect || math.Abs(*row.CostUSD-wantCost) > 1e-12 {
			t.Fatalf("incorrect independent grade or cost: %+v", row)
		}
	}
	for _, task := range u.tasks {
		if !seen[[2]string{task.ID, ref}] || !seen[[2]string{task.ID, alt}] {
			t.Fatalf("task %s was not matched", task.ID)
		}
		answer, _ := json.Marshal(task.Example)
		if strings.Contains(raw, string(answer)) {
			t.Fatal("private grader answer reached the persisted report")
		}
	}
	for _, secret := range []string{f.admin, f.store.key, comparisonCredential(comparisonReference), comparisonCredential(comparisonCandidate), `"messages"`, `"answer"`} {
		if strings.Contains(raw, secret) {
			t.Fatal("private request or key reached the persisted report")
		}
	}
	for _, score := range r.Scores {
		if score.Eligible || score.PerSuccessUSD == nil || score.TotalUSD == nil {
			t.Fatalf("invalid development score: %+v", score)
		}
		if score.ID == alt {
			wantSuccess := score.Tasks
			if score.Family == u.tasks[0].Family {
				wantSuccess--
			}
			want := float64(score.Tasks) * altCost / float64(wantSuccess)
			if score.Successful != wantSuccess || math.Abs(*score.PerSuccessUSD-want) > 1e-12 || score.Savings == nil || math.Abs(*score.Savings-(1-want/refCost)) > 1e-12 || score.BreakEven == nil || *score.BreakEven != int(math.Ceil(*r.Cost/(refCost-want))) {
				t.Fatalf("incorrect candidate economics: %+v", score)
			}
		}
	}
	if len(r.Scores) != 6 {
		t.Fatalf("missing per-workload scores: %d", len(r.Scores))
	}
	f.send("/admin/tests/run", f.admin, object{"token": q.Token}, 409)
	if u.dispatch.Load() != 56 {
		t.Fatal("consumed preview dispatched twice")
	}
}

func TestComparisonPreviewRejectsStaleUnpricedAndOverCap(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
	req := comparisonRequest(ref, alt)
	q := comparisonQuote(f, req)
	edit := comparisonInput(u, comparisonCandidate, true)
	edit.ID = alt
	edit.Label = "edited candidate"
	f.add(edit)
	f.send("/admin/verify", f.admin, object{"id": alt}, 200)
	f.send("/admin/tests/run", f.admin, object{"token": q.Token}, 409)
	zero := 0.0
	req.Cap = &zero
	over := comparisonQuote(f, req)
	if over.WithinCap || over.Token != "" || over.Ceiling <= 0 {
		t.Fatal("over-budget comparison received an executable quote")
	}
	f.send("/admin/tests/run", f.admin, object{"token": over.Token}, 409)
	edit.InputRate, edit.OutputRate = nil, nil
	f.add(edit)
	f.send("/admin/verify", f.admin, object{"id": alt}, 200)
	f.send("/admin/tests/preview", f.admin, comparisonRequest(ref, alt), 400)
	if u.dispatch.Load() != 0 {
		t.Fatal("stale or unpriced quote dispatched inference")
	}
}

func TestComparisonRateLimitStopsAndSignalsQuota(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
	req := comparisonRequest(ref, alt)
	q := comparisonQuote(f, req)
	u.mode.Store(1)
	run := comparisonStart(f, q)
	r, raw := comparisonWait(f, run.ID)
	if r.Status != "failed" || r.Eligible || r.Done != 1 || len(r.Rows) != 1 || r.Cost != nil || r.Held <= 0 || u.dispatch.Load() != 1 || !strings.Contains(r.Detail, "429") {
		t.Fatalf("rate error did not stop the run: status=%s rows=%d held=%f detail=%s", r.Status, len(r.Rows), r.Held, r.Detail)
	}
	if strings.Contains(raw, "comparison-private-provider-error") {
		t.Fatal("private upstream rate-limit body reached the persisted report")
	}
	list := comparisonDecode[struct {
		Quotas []Quota `json:"quotas"`
	}](t, f.send("/admin/tests", f.admin, nil, 200))
	if len(list.Quotas) != 1 || list.Quotas[0].ID != ref || !list.Quotas[0].Blocked || list.Quotas[0].Requests == nil || *list.Quotas[0].Requests != 0 || list.Quotas[0].ResetAt == nil {
		t.Fatalf("rate-limit quota was not exposed: %+v", list.Quotas)
	}
	f.send("/admin/tests/preview", f.admin, req, 400)
	if u.dispatch.Load() != 1 || f.state().Pinned != "demo" {
		t.Fatal("quota exhaustion retried or changed the active model")
	}
}

func TestComparisonCancellationStopsOutstandingCall(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
	q := comparisonQuote(f, comparisonRequest(ref, alt))
	u.mode.Store(2)
	run := comparisonStart(f, q)
	select {
	case <-u.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not receive comparison call")
	}
	f.send("/admin/tests/cancel", f.store.key, object{"id": run.ID}, 401)
	f.send("/admin/tests/cancel", f.admin, object{"id": run.ID}, 200)
	r, _ := comparisonWait(f, run.ID)
	if r.Status != "canceled" || r.Eligible || r.Done != 1 || r.Cost != nil || r.Held <= 0 || r.Held >= q.Ceiling || u.dispatch.Load() != 1 || f.state().Pinned != "demo" {
		t.Fatalf("cancellation did not release unsent work: status=%s done=%d held=%f dispatched=%d", r.Status, r.Done, r.Held, u.dispatch.Load())
	}
}
