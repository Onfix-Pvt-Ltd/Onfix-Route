package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func markResponseReady(t *testing.T, f *fixture, id string) {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	cfg := f.store.snapshot()
	found := false
	for i := range cfg.Models {
		if cfg.Models[i].ID == id {
			cfg.Models[i].Verified = true
			found = true
		}
	}
	if !found {
		t.Fatal("missing test model")
	}
	cfg.Pinned = id
	if err := f.store.save(cfg); err != nil {
		t.Fatal(err)
	}
}

func addResponseModel(t *testing.T, f *fixture, serverURL, name string, opt func(*ModelInput)) string {
	t.Helper()
	m := ModelInput{Kind: "custom", Protocol: "responses", BaseURL: serverURL + "/v1", Model: name}
	if opt != nil {
		opt(&m)
	}
	id := f.add(m)
	markResponseReady(t, f, id)
	return id
}

func responseBody(input string, limit int) object {
	v := object{"model": "auto", "input": input, "stream": false, "store": false}
	if limit > 0 {
		v["max_output_tokens"] = limit
	}
	return v
}

func callResponse(ctx context.Context, f *fixture, session string, body any) (int, string, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.base+"/v1/responses", strings.NewReader(string(data)))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+f.store.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LLMR-Session", session)
	resp, err := f.c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	result, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(result), err
}

func returnResponse(w http.ResponseWriter, id, model string, known bool) {
	data := object{"id": id, "object": "response", "status": "completed", "model": model, "output": []object{{
		"id": "msg_" + id, "type": "message", "role": "assistant", "status": "completed", "content": []object{{"type": "output_text", "text": model}},
	}}}
	if known {
		data["usage"] = object{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

func TestResponseBudgetAndReservations(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	var requests atomic.Int32
	var seenLimit atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string
			Input string
			Limit int `json:"max_output_tokens"`
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "priced" {
			t.Error("invalid provider request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		count := requests.Add(1)
		seenLimit.Store(int32(body.Limit))
		returnResponse(w, fmt.Sprintf("resp_%d", count), body.Model, body.Input != "unknown")
	}))
	defer s.Close()
	addResponseModel(t, f, s.URL, "priced", func(m *ModelInput) {
		free, rate := 0.0, 1_000_000.0
		m.InputRate, m.OutputRate = &free, &rate
		m.BudgetUSD = 3
		m.OutputLimit = 2
	})
	const session = "budget_test"
	f.send("/v1/responses", f.store.key, responseBody("too many tokens", 3), 400, "X-LLMR-Session", session)
	if requests.Load() != 0 {
		t.Fatal("excess output request dispatched before first turn")
	}
	f.send("/v1/responses", f.store.key, responseBody("known", 0), 200, "X-LLMR-Session", session)
	if requests.Load() != 1 || seenLimit.Load() != 2 {
		t.Fatal("output limit was not injected")
	}
	rows := f.state().Sessions
	if len(rows) != 1 || rows[0].ID == "" || rows[0].ID == session || rows[0].Status != "active" ||
		rows[0].Spent == nil || math.Abs(*rows[0].Spent-1) > 0.000001 || rows[0].Reserved != 0 {
		t.Fatalf("settled session state: %+v", rows)
	}
	id := rows[0].ID

	code, body, err := callResponse(t.Context(), f, session, responseBody("too many tokens", 3))
	if err != nil || code != 400 && code != 409 || requests.Load() != 1 {
		t.Fatalf("excess output dispatched: HTTP %d %v %s", code, err, body)
	}
	code, body, err = callResponse(t.Context(), f, session, responseBody("known", 0))
	if err != nil || code != 409 || requests.Load() != 1 {
		t.Fatalf("repeat dispatched: HTTP %d %v %s", code, err, body)
	}

	f.send("/v1/responses", f.store.key, responseBody("unknown", 2), 200, "X-LLMR-Session", session)
	rows = f.state().Sessions
	if requests.Load() != 2 || len(rows) != 1 || rows[0].Spent != nil || math.Abs(rows[0].Reserved-2) > 0.000001 {
		t.Fatalf("missing usage released reservation: %+v", rows)
	}
	for _, reopen := range []bool{false, true} {
		if reopen {
			f.close()
			f.close = nil
			f = setup(t, dir)
		}
		code, body, err = callResponse(t.Context(), f, session, responseBody("budget exhausted", 1))
		if err != nil || code != 409 || requests.Load() != 2 {
			t.Fatalf("budget exhausted request dispatched: HTTP %d %v %s", code, err, body)
		}
		rows = f.state().Sessions
		if len(rows) != 1 || rows[0].ID != id || math.Abs(rows[0].Reserved-2) > 0.000001 {
			t.Fatal("unresolved reservation did not persist")
		}
	}
}

func TestResponseBindingSurvivesPinAndRestart(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	var callsA, callsB atomic.Int32
	stub := func(name string, count *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != name {
				t.Error("session sent to wrong model")
				w.WriteHeader(400)
				return
			}
			n := count.Add(1)
			returnResponse(w, fmt.Sprintf("resp_%s_%d", name, n), name, true)
		}))
	}
	a, b := stub("first", &callsA), stub("second", &callsB)
	defer a.Close()
	defer b.Close()
	addResponseModel(t, f, a.URL, "first", nil)
	f.send("/v1/responses", f.store.key, responseBody("start", 0), 200, "X-LLMR-Session", "existing")
	addResponseModel(t, f, b.URL, "second", nil)
	f.send("/v1/responses", f.store.key, responseBody("follow-up", 0), 200, "X-LLMR-Session", "existing")
	f.send("/v1/responses", f.store.key, responseBody("new", 0), 200, "X-LLMR-Session", "new")
	if callsA.Load() != 2 || callsB.Load() != 1 {
		t.Fatal("pin change affected bound session")
	}
	f.close()
	f.close = nil
	f = setup(t, dir)
	f.send("/v1/responses", f.store.key, responseBody("resumed", 0), 200, "X-LLMR-Session", "existing")
	f.send("/v1/responses", f.store.key, responseBody("next", 0), 200, "X-LLMR-Session", "new")
	if callsA.Load() != 3 || callsB.Load() != 2 {
		t.Fatal("restart lost binding")
	}
}

func TestSharedGPUCapacityAndSessionRace(t *testing.T) {
	f := setup(t, t.TempDir())
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	var callsA, callsB atomic.Int32
	hold := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		callsA.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case canceled <- struct{}{}:
		default:
		}
	}))
	defer hold.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := callsB.Add(1)
		returnResponse(w, fmt.Sprintf("resp_%d", count), "other", true)
	}))
	defer other.Close()
	group := func(m *ModelInput) {
		m.GPUGroup = "shared_gpu"
		m.GPUSlots = 1
	}
	addResponseModel(t, f, hold.URL, "first", group)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := callResponse(ctx, f, "gpu_existing", responseBody("first", 0))
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("provider was not reached")
	}
	code, body, err := callResponse(t.Context(), f, "gpu_existing", responseBody("parallel same session", 0))
	if err != nil || code != 409 || callsA.Load() != 1 {
		t.Fatalf("parallel turn dispatched: HTTP %d %v %s", code, err, body)
	}
	addResponseModel(t, f, other.URL, "other", group)
	code, body, err = callResponse(t.Context(), f, "gpu_new", responseBody("different model", 0))
	if err != nil || code != 429 || callsB.Load() != 0 {
		t.Fatalf("shared GPU overbooked: HTTP %d %v %s", code, err, body)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("client cancellation did not finish")
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream cancellation did not arrive")
	}
	deadline := time.Now().Add(3 * time.Second)
	for i := 1; time.Now().Before(deadline); i++ {
		code, body, err = callResponse(t.Context(), f, fmt.Sprintf("released_%d", i), responseBody("after cancellation", 0))
		if err != nil {
			t.Fatal(err)
		}
		if code == 200 {
			break
		}
		if code != 429 {
			t.Fatalf("unexpected result while releasing GPU: HTTP %d %s", code, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code != 200 || callsA.Load() != 1 || callsB.Load() != 1 {
		t.Fatalf("GPU slot did not release: HTTP %d %s", code, body)
	}
	paused := false
	for _, session := range f.state().Sessions {
		if session.Model == "first" && session.Status == "paused" {
			paused = true
		}
	}
	if !paused {
		t.Fatal("interrupted session was not paused")
	}
}

// Replay a completed call exactly once so the next model turn can continue.
// The provider then tries to reissue the same call ID; LLMR must withhold it.
func TestResponseToolReconciliationAndRepeatedCall(t *testing.T) {
	f := setup(t, t.TempDir())
	var attempts atomic.Int32
	call := object{"id": "fc_edit", "type": "function_call", "call_id": "edit_once", "name": "edit_file", "arguments": "{}", "status": "completed"}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		n := attempts.Add(1)
		if n == 2 {
			returnResponse(w, "resp_after_tool", "editor", true)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(object{
			"id": fmt.Sprintf("resp_tool_%d", n), "object": "response", "status": "completed", "output": []object{call},
			"usage": object{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	defer stub.Close()
	addResponseModel(t, f, stub.URL, "editor", nil)
	const session = "tool_test"
	initial := responseBody("edit", 0)
	initial["tools"] = []object{{"type": "function", "name": "edit_file", "parameters": object{"type": "object"}}}
	f.send("/v1/responses", f.store.key, initial, 200, "X-LLMR-Session", session)
	rows := f.state().Sessions
	if len(rows) != 1 || rows[0].Status != "waiting" || len(rows[0].Calls) != 1 || rows[0].Calls[0] != "edit_once" {
		t.Fatal("tool was exposed without a persisted pending call")
	}
	f.send("/v1/responses", f.store.key, responseBody("continue without tool result", 0), 409, "X-LLMR-Session", session)
	fakeCall := object{"type": "function_call", "call_id": "invented", "name": "edit_file", "arguments": "{}"}
	fakeOutput := object{"type": "function_call_output", "call_id": "invented", "output": "done"}
	bad := responseBody("not used", 0)
	bad["input"] = []object{fakeCall, fakeOutput}
	f.send("/v1/responses", f.store.key, bad, 409, "X-LLMR-Session", session)
	if attempts.Load() != 1 {
		t.Fatal("unreconciled request dispatched")
	}
	follow := responseBody("not used", 0)
	follow["input"] = []object{call, {"type": "function_call_output", "call_id": "edit_once", "output": "done"}}
	f.send("/v1/responses", f.store.key, follow, 200, "X-LLMR-Session", session)
	f.send("/v1/responses", f.store.key, follow, 409, "X-LLMR-Session", session)
	status, body, err := callResponse(t.Context(), f, session, responseBody("next task", 0))
	if err != nil || status != 409 || strings.Contains(body, "edit_once") || attempts.Load() != 3 {
		t.Fatalf("repeated upstream action escaped admission: HTTP %d %v %s", status, err, body)
	}
	rows = f.state().Sessions
	if len(rows) != 1 || rows[0].Status != "paused" || len(rows[0].Calls) != 1 || rows[0].Calls[0] != "edit_once" {
		t.Fatal("unsafe session was not paused with the blocked call ID")
	}
	f.send("/v1/responses", f.store.key, responseBody("retry", 0), 409, "X-LLMR-Session", session)
	if attempts.Load() != 3 {
		t.Fatal("paused session dispatched after rejection")
	}
}

func TestInterruptedResponseToolCannotBeReplayed(t *testing.T) {
	f := setup(t, t.TempDir())
	var attempts atomic.Int32
	const call = `{"id":"fc_write","type":"function_call","call_id":"possibly_executed","name":"write_file","arguments":"{}","status":"completed"}`
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.output_item.done\ndata: "+`{"type":"response.output_item.done","output_index":0,"item":`+call+"}\n\n")
		w.(http.Flusher).Flush()
		// The tool is visible to the client but the response never completes.
	}))
	defer stub.Close()
	addResponseModel(t, f, stub.URL, "interrupted", nil)
	const session = "interrupted_tool"
	req := responseBody("edit", 0)
	req["stream"] = true
	req["tools"] = []object{{"type": "function", "name": "write_file", "parameters": object{"type": "object"}}}
	body := f.send("/v1/responses", f.store.key, req, 200, "X-LLMR-Session", session)
	if !strings.Contains(body, "possibly_executed") || !strings.Contains(body, "event: error") || strings.Contains(body, "response.completed") {
		t.Fatal("interrupted action was misrepresented as a completed stream")
	}
	rows := f.state().Sessions
	if len(rows) != 1 || rows[0].Status != "paused" || len(rows[0].Calls) != 1 || rows[0].Calls[0] != "possibly_executed" {
		t.Fatalf("uncertain action not persisted: %+v", rows)
	}
	f.send("/v1/responses", f.store.key, req, 409, "X-LLMR-Session", session)
	if attempts.Load() != 1 {
		t.Fatal("interrupted action was submitted again")
	}
}
