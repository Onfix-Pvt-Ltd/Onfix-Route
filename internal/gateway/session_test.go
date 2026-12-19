package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/responses"
)

func TestCrashWithInFlightChargeAndTool(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	var count atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1); returnResponse(w, "resp_1", "model", true) }))
	defer h.Close()
	addResponseModel(t, f, h.URL, "model", func(m *ModelInput) {
		free, dollar := 0.0, 1_000_000.0
		m.InputRate = &free
		m.OutputRate = &dollar
		m.BudgetUSD = 6
		m.OutputLimit = 5
	})
	req := httptest.NewRequest("POST", f.base+"/v1/responses", nil)
	req.Header.Set("Session-Id", "private-identifier")
	sel, err := f.selectRoute("")
	if err != nil {
		t.Fatal(err)
	}
	rec := newReceipt(sel, true)
	body, _ := json.Marshal(responseBody("sensitive prompt", 5))
	hold, d := f.admit(req, sel, body, &rec, nil, false)
	if d != nil {
		t.Fatal(d)
	}
	if err = hold.before(responses.Call{ID: "persist-me", Type: "function_call", Name: "not-retained"}); err != nil {
		t.Fatal(err)
	}
	// Simulate process loss after dispatch. Do not settle the charge.
	f.close()
	f.close = nil
	f = setup(t, dir)
	rows := f.state().Sessions
	if len(rows) != 1 || rows[0].Status != "paused" || rows[0].Spent != nil || rows[0].Reserved != 5 || len(rows[0].Calls) != 1 || rows[0].Calls[0] != "persist-me" {
		t.Fatal("lost unresolved effect or charge", rows)
	}
	var b []byte
	if err := f.store.db.QueryRow("SELECT state FROM jobs WHERE id=?", rows[0].ID).Scan(&b); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"sensitive prompt", "private-identifier", "not-retained"} {
		if strings.Contains(string(b), word) {
			t.Fatal("journal contains private data")
		}
	}
	for _, action := range []string{"clear", "sessions/end"} {
		f.send("/admin/"+action, f.admin, object{"id": rows[0].ID}, 200)
		f.send("/v1/responses", f.store.key, responseBody("retry", 1), 409, "Session-Id", "private-identifier")
	}
	if count.Load() != 0 || len(f.state().Sessions) != 0 {
		t.Fatal("closed thread was revived")
	}
	j, err := f.jobs.load(rows[0].ID)
	if err != nil || j == nil || j.Status != "closed" || j.Reserved != 5 {
		t.Fatal("lost closed charge")
	}
}

func TestStatelessGateAndDeadline(t *testing.T) {
	f := setup(t, t.TempDir())
	var count atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1); returnResponse(w, "resp_1", "model", true) }))
	defer h.Close()
	addResponseModel(t, f, h.URL, "model", func(m *ModelInput) { m.DeadlineSeconds = 10 })
	for _, x := range []object{
		{"previous_response_id": "resp_old"}, {"background": true}, {"store": true}, {"conversation": "c"},
		{"input": []object{{"type": "item_reference", "id": "stored"}}},
		{"input": []object{{"role": "user", "content": []object{{"type": "input_image", "image_url": "https://example.invalid/pixel"}}}}},
		{"tools": []object{{"type": "function", "name": "f"}}}, {"tools": []object{{"type": "web_search"}}},
	} {
		body := responseBody("test", 1)
		for k, v := range x {
			body[k] = v
		}
		f.send("/v1/responses", f.store.key, body, 400)
	}
	f.send("/v1/responses", f.store.key, nil, 405, "Upgrade", "websocket")
	f.send("/v1/chat/completions", f.store.key, chatBody(false), 400)
	f.send("/llmr/v1/plan", f.store.key, responseBody("hello", 1), 200, "Session-Id", "session")
	if count.Load() != 0 || len(f.state().Sessions) != 0 {
		t.Fatal("rejected requests or preview created work")
	}
	f.send("/v1/responses", f.store.key, responseBody("hello", 1), 200, "Session-Id", "session", "Idempotency-Key", "once")
	f.send("/v1/responses", f.store.key, responseBody("different", 1), 409, "Session-Id", "session", "Idempotency-Key", "once")
	s := f.state().Sessions[0]
	if s.Deadline == nil || time.Until(*s.Deadline) > 10*time.Second {
		t.Fatal("missing session deadline")
	}
	j, err := f.jobs.load(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Second)
	j.Deadline = &past
	if err := f.jobs.save(j, true); err != nil {
		t.Fatal(err)
	}
	f.send("/v1/responses", f.store.key, responseBody("new turn", 1), 408, "Session-Id", "session")
	if count.Load() != 1 || f.state().Sessions[0].Status != "expired" {
		t.Fatal("expired session dispatched")
	}
}

func TestBoundRevisionCannotFollowEdits(t *testing.T) {
	f := setup(t, t.TempDir())
	var count atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1); returnResponse(w, "resp_1", "model", true) }))
	defer h.Close()
	id := addResponseModel(t, f, h.URL, "model", nil)
	f.send("/v1/responses", f.store.key, responseBody("first", 1), 200, "Session-Id", "session")
	f.send("/admin/pin", f.admin, object{"id": "demo"}, 200)
	f.add(ModelInput{ID: id, BaseURL: h.URL + "/v1", Protocol: "responses", Kind: "custom", Model: "changed"})
	markResponseReady(t, f, id)
	f.send("/v1/responses", f.store.key, responseBody("do not move", 1), 409, "Session-Id", "session")
	if count.Load() != 1 {
		t.Fatal("moved a bound deployment")
	}
}

func TestScopedLaunchCredentials(t *testing.T) {
	f := setup(t, t.TempDir())
	k := token("launch_")
	f.launches[k] = time.Now().Add(time.Minute)
	f.send("/v1/models", k, nil, 200)
	f.send("/admin/key", k, nil, 401)
	f.send("/v1/chat/completions", k, chatBody(false), 401)
	f.send("/v1/responses", k, responseBody("hello", 1), 401)
	f.send("/v1/responses", k, responseBody("hello", 1), 400, "Session-Id", "agent")
	f.send("/admin/codex/release", f.admin, object{"key": k}, 200)
	f.send("/v1/models", k, nil, 401)
}
