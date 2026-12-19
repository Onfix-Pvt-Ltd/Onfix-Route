package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const replyOK = `{"choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`

func checkApproval(m workspaceItem) object {
	return object{"id": m.ID, "revision": m.Revision, "confirm": true, "check_id": m.Health.CheckID}
}

func loginChat(f *fixture) {
	f.send("/admin/login", "", object{"token": f.admin}, 200)
}

func TestReplyCheckOnce(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	loginChat(f)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	f.local.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		if r.Method == "GET" {
			return 200, `{"models":[{"name":"local-model"},{"name":"text-embedding-3"}]}`
		}
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		var p struct {
			Model    string
			Messages []chatTurn
			Limit    int `json:"max_tokens"`
		}
		if json.NewDecoder(r.Body).Decode(&p) != nil || p.Model != "local-model" || p.Limit != 128 || len(p.Messages) != 1 || p.Messages[0] != (chatTurn{"user", replyCheckText}) {
			t.Error("unexpected check input")
		}
		return 200, replyOK
	})
	f.send(wsPath+"/connect", "", object{"provider": "ollama"}, 200)
	rows := catalogFor(t, f, "ollama")
	m := rows[0]
	if len(rows) != 2 || m.Health == nil || m.Health.CheckID == "" || !m.Health.CanCheck || m.Health.State != "untested" || !m.Health.Compatible || rows[1].Health.CanCheck || rows[1].Health.Compatible || rows[1].Status != "unavailable" || calls.Load() != 0 {
		t.Fatal("preflight", rows)
	}
	more := catalogFor(t, f, "ollama")
	if more[0].Health.CheckID != m.Health.CheckID {
		t.Fatal("GET invalidated confirmation")
	}
	in := checkApproval(m)
	f.send(wsPath+"/check", "", in, 403)
	for _, field := range []string{"confirm", "id", "revision", "check_id", "messages"} {
		bad := checkApproval(m)
		if field == "messages" {
			bad[field] = []chatTurn{{"user", "override"}}
		} else {
			delete(bad, field)
		}
		f.send(wsPath+"/check", "", bad, 400, "Origin", f.base)
	}
	if calls.Load() != 0 {
		t.Fatal("discovery or unconfirmed test sent a message")
	}
	done := make(chan int, 1)
	go func() {
		data, _ := json.Marshal(in)
		req, _ := http.NewRequest("POST", f.base+wsPath+"/check", strings.NewReader(string(data)))
		req.Header.Set("Origin", f.base)
		req.Header.Set("Content-Type", "application/json")
		res, err := f.c.Do(req)
		if err != nil {
			done <- 0
			return
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if strings.Contains(string(raw), "OK") || !strings.Contains(string(raw), `"ok":true`) {
			done <- 0
			return
		}
		done <- res.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("check did not start")
	}
	func() {
		defer close(release)
		f.send(wsPath+"/check", "", in, 409, "Origin", f.base)
		if catalogFor(t, f, "ollama")[0].Health.CanCheck {
			t.Fatal("offered overlapping check")
		}
	}()
	if <-done != 200 {
		t.Fatal("first approval failed")
	}
	f.send(wsPath+"/check", "", in, 409, "Origin", f.base)
	first := catalogFor(t, f, "ollama")[0]
	if calls.Load() != 1 || first.Health.State != "ready" || first.Health.CheckID == m.Health.CheckID || first.Health.LastSuccess.IsZero() || first.Health.LatencyMS <= 0 {
		t.Fatal("ready state", first.Health)
	}
	s := f.state()
	if len(s.Receipts) != 1 || s.Receipts[0].Scope != "reply_check" || s.Receipts[0].Attempts != 1 || s.Pinned != "demo" || len(s.Models) != 1 || len(s.Sessions) != 0 {
		t.Fatal("check changed normal routing")
	}
	f.close()
	f.close = nil
	f = setup(t, dir)
	loginChat(f)
	after := catalogFor(t, f, "ollama")[0]
	if after.Health.State != "ready" || !after.Health.LastSuccess.Equal(first.Health.LastSuccess) || after.Health.CheckID == first.Health.CheckID {
		t.Fatal("did not preserve evidence or rotate confirmation")
	}
	f.send(wsPath+"/check", "", checkApproval(first), 409, "Origin", f.base)
}

func TestReplyHealthLifecycle(t *testing.T) {
	f := setup(t, t.TempDir())
	loginChat(f)
	f.send("/admin/policy", "", object{"local_only": false}, 200)
	var sends, phase atomic.Int32
	f.hosted.Transport = matrixTransport(func(r *http.Request) (*http.Response, error) {
		status, response := 200, replyOK
		h := http.Header{}
		if r.Method == "GET" {
			response = `{"models":[{"name":"models/a","outputTokenLimit":32,"supportedGenerationMethods":["generateContent"]},{"name":"models/b","outputTokenLimit":0,"supportedGenerationMethods":["generateContent"]},{"name":"models/skip","supportedGenerationMethods":["countTokens"]}]}`
			switch phase.Load() {
			case 1:
				status, response = 503, "gateway down"
			case 2:
				response = strings.Replace(response, ":32,", ":48,", 1)
			}
		} else {
			var payload struct {
				Limit int `json:"max_tokens"`
			}
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Limit != 32 {
				t.Error("catalog limit ignored", payload)
			}
			switch sends.Add(1) {
			case 2:
				status, response = 400, `{"error":{"message":"low credit balance private-detail"}}`
			case 4:
				status, response = 429, `{"error":{"message":"slow down private-detail"}}`
				h.Set("Retry-After", "90")
				h.Set("X-RateLimit-Remaining-Requests", "0")
				h.Set("X-RateLimit-Reset-Requests", "25s")
			}
		}
		return &http.Response{Request: r, Header: h, StatusCode: status, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	request := object{"provider": "gemini"}
	f.send(wsPath+"/connect", "", object{"provider": "gemini", "secret": fixtureKey}, 200)
	rows := catalogFor(t, f, "gemini")
	if len(rows) != 2 || rows[1].Health.Compatible || rows[1].Health.CanCheck || sends.Load() != 0 {
		t.Fatal("catalog compatibility")
	}
	m := rows[0]
	f.send(wsPath+"/send", "", askItem(rows[1]), 409)
	f.send(wsPath+"/send", "", askItem(m), 200)
	first := catalogFor(t, f, "gemini")[0]
	phase.Store(1)
	f.send(wsPath+"/refresh", "", request, 409)
	stale := catalogFor(t, f, "gemini")[0]
	if stale.Health.State != "stale" || stale.ID != m.ID || stale.Health.Action != "refresh" {
		t.Fatal(stale.Health)
	}
	phase.Store(0)
	f.send(wsPath+"/refresh", "", request, 200)
	f.send(wsPath+"/check", "", checkApproval(first), 409, "Origin", f.base)
	ok := catalogFor(t, f, "gemini")[0]
	if ok.Health.State != "ready" {
		t.Fatal("lost durable evidence")
	}
	f.send(wsPath+"/check", "", checkApproval(ok), 502, "Origin", f.base)
	f.send(wsPath+"/refresh", "", request, 200)
	issue := catalogFor(t, f, "gemini")[0]
	if issue.Health.State != "issue" || issue.Health.Action != "billing" || !issue.Health.LastSuccess.Equal(first.Health.LastSuccess) || strings.Contains(issue.Detail, "private-detail") {
		t.Fatal("failure did not survive refresh", issue)
	}
	f.send(wsPath+"/send", "", askItem(m), 200)
	ready := catalogFor(t, f, "gemini")[0]
	if ready.Health.State != "ready" || ready.Health.Action != "" || ready.Detail != "" {
		t.Fatal("recovery", ready)
	}
	phase.Store(2)
	f.send(wsPath+"/refresh", "", request, 200)
	changed := catalogFor(t, f, "gemini")[0]
	if changed.Health.State != "untested" || !changed.Health.LastSuccess.IsZero() {
		t.Fatal("new contract inherited success")
	}
	phase.Store(0)
	f.send(wsPath+"/refresh", "", request, 200)
	f.send(wsPath+"/send", "", askItem(m), 502)
	until := time.Now().Add(80 * time.Second)
	limited := catalogFor(t, f, "gemini")[0]
	if limited.Health.State != "limited" || limited.Health.CanCheck || !limited.Health.RetryAt.After(until) || limited.Status != "blocked" {
		t.Fatal("cooldown", limited.Health)
	}
	f.send(wsPath+"/refresh", "", request, 200)
	f.send(wsPath+"/send", "", askItem(m), 429)
	f.send("/admin/policy", "", object{"local_only": true}, 200)
	locked := catalogFor(t, f, "gemini")[0]
	if locked.Health.State != "blocked" || locked.Health.Action != "policy" || sends.Load() != 4 {
		t.Fatal("policy override", locked)
	}
}

func TestReplyHealthAgeAndContract(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-replyFreshness - time.Second)
	a := &account{Provider: "ollama"}
	e := entry{Model: "a", Protocol: "chat", Ready: true, Evidence: &replyEvidence{LastSuccess: old, CheckedAt: old}}
	item := workspaceItem{Status: "discovered", Local: true}
	item.applyHealth(a, e, false, now)
	if item.Health.State != "stale" || item.Status == "ready" || !item.Health.CanCheck {
		t.Fatal(item)
	}
	e.Evidence.RetryAt = now.Add(-time.Second)
	e.Ready = false
	e.Detail = "Limited"
	item.applyHealth(a, e, false, now)
	if item.Health.State != "issue" || !item.Health.CanCheck || !item.Health.RetryAt.IsZero() {
		t.Fatal("expiry", item)
	}
	e.Protocol = "responses"
	e.preflight("ollama")
	if e.Unsupported == "" {
		t.Fatal("protocol drift accepted")
	}
	x := reconcile([]entry{e}, []entry{{Model: "a", Protocol: "chat"}})[0]
	if x.Evidence != nil || x.Detail != "" {
		t.Fatal("wrong transport inherited evidence")
	}
}

func TestReplyEvidenceMigration(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	a := &account{Provider: "ollama", Revision: "matched", Catalog: []entry{
		{Model: "demo-a", Protocol: "chat", Ready: true}, {Model: "demo-b", Protocol: "chat", Ready: true},
	}}
	f.store.mu.Lock()
	err := f.store.saveAccount(a.Provider, a)
	f.store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range a.Catalog {
		rec := Receipt{ID: row.Model, At: time.Now().UTC(), Scope: "workspace", Model: row.Model, ModelID: a.id(row), ModelRevision: a.Revision, Protocol: row.Protocol, Status: "completed", TotalMS: 320}
		if i == 1 {
			rec.ModelRevision = "unrelated"
		}
		f.record(rec)
	}
	f.close()
	f.close = nil
	f = setup(t, dir)
	rows := catalogFor(t, f, a.Provider)
	if rows[0].Health.State != "ready" || rows[0].Health.LatencyMS != 320 || rows[1].Health.State != "stale" {
		t.Fatal(rows)
	}
}

func TestReplyDuringRefresh(t *testing.T) {
	f := setup(t, t.TempDir())
	var lists atomic.Int32
	listing, release := make(chan struct{}), make(chan struct{})
	f.local.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		if r.Method == "GET" {
			if lists.Add(1) == 2 {
				close(listing)
				select {
				case <-release:
				case <-r.Context().Done():
					return 500, ""
				}
			}
			return 200, `{"models":[{"name":"fixture"}]}`
		}
		return 200, replyOK
	})
	req := providerInput{Provider: "ollama"}
	if err := f.syncProvider(t.Context(), req, false); err != nil {
		t.Fatal(err)
	}
	model := catalogFor(t, f, "ollama")[0]
	done := make(chan error, 1)
	go func() { done <- f.syncProvider(t.Context(), req, true) }()
	select {
	case <-listing:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not start")
	}
	func() {
		defer close(release)
		f.send(wsPath+"/send", f.admin, askItem(model), 200)
	}()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m := catalogFor(t, f, "ollama")[0]
	if m.Health.State != "ready" || m.Health.LastSuccess.IsZero() {
		t.Fatal("concurrent refresh lost evidence")
	}
}
