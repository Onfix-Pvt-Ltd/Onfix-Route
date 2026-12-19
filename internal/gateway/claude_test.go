package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/messages"
)

func TestClaudeGrants(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("requires Claude Code on PATH")
	}
	f := setup(t, t.TempDir())
	var hits atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" {
			t.Error("forwarded credentials")
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"input_tokens":20}`)
	}))
	defer h.Close()
	id := f.add(ModelInput{Kind: "custom", Protocol: "messages", Model: "example", BaseURL: h.URL + "/v1"})
	f.send("/admin/claude/connect", f.admin, object{"id": id}, 409)
	f.store.mu.Lock()
	cfg := f.store.snapshot()
	cfg.Models[1].Verified = true
	err := f.store.save(cfg)
	f.store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	admin := func(action string, code int) string {
		return f.send("/admin/claude/"+action, f.admin, object{"id": id}, code)
	}
	launch := func() string {
		var v struct{ Key string }
		if json.Unmarshal([]byte(admin("launch", 200)), &v) != nil || v.Key == "" {
			t.Fatal("no launch key")
		}
		return v.Key
	}
	admin("launch", 409)
	admin("connect", 200)
	key := launch()
	body := object{"model": "auto", "messages": []object{{"role": "user", "content": "sample"}}}
	count := func(k string, code int) {
		f.send("/v1/messages/count_tokens", k, body, code, "anthropic-version", messagesVersion)
	}
	count(key, 200)
	f.send("/admin/state", key, nil, 401)
	f.send("/v1/chat/completions", key, chatBody(true), 401)
	f.send("/v1/responses", key, object{}, 401)
	f.send("/llmr/v1/plan", key, body, 401)
	f.send("/v1/messages?api_key=test", key, body, 400, "anthropic-version", messagesVersion)
	f.send("/v1/messages", key, body, 401, "x-api-key", f.store.key)
	f.send("/admin/claude/release", f.admin, object{"key": key}, 200)
	count(key, 401)
	key = launch()
	admin("disconnect", 200)
	count(key, 401)
	admin("connect", 200)
	count(key, 401)
	key = launch()
	f.launchesMu.Lock()
	v := f.claudeKeys[key]
	v.Expires = time.Now().Add(-time.Second)
	f.claudeKeys[key] = v
	f.launchesMu.Unlock()
	count(key, 401)
	key = launch()
	f.add(ModelInput{ID: id, Kind: "custom", Protocol: "messages", Model: "changed", BaseURL: h.URL + "/v1"})
	admin("launch", 409)
	count(key, 409)
	if hits.Load() != 1 || f.state().Pinned != "demo" || f.state().Claude.Current {
		t.Fatal("grant restrictions failed")
	}
}

func TestMessageControlKeys(t *testing.T) {
	for _, raw := range []string{
		`{"messages":[{"role":"assistant","content":[{"type":"tool_use","TYPE":"text"}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"text","type":"image"}]}]}`,
		`{"tools":[{"Name":"Read","name":"Write"}]}`,
		`{"Model":"wrong","model":"auto"}`,
	} {
		if messages.ValidControls([]byte(raw)) {
			t.Errorf("ambiguous control accepted: %s", raw)
		}
	}
	if !messages.ValidControls([]byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","input":{"AccountID":123}}]}],"tools":[{"name":"x","input_schema":{"properties":{"CustomerID":{"type":"string"}}}}]}`)) {
		t.Fatal("case-sensitive schema should survive")
	}
}

func TestAnthropicQuotaReset(t *testing.T) {
	var q quotaBook
	now := time.Now().UTC().Truncate(time.Second)
	until := now.Add(3 * time.Minute)
	h := http.Header{}
	h.Set("anthropic-ratelimit-requests-remaining", "0")
	h.Set("anthropic-ratelimit-requests-reset", until.Format(time.RFC3339))
	h.Set("anthropic-ratelimit-tokens-remaining", "2000")
	h.Set("anthropic-ratelimit-tokens-reset", until.Format(time.RFC3339))
	q.observe("model", "new", 200, h, now)
	entry := q.entries["model"].live(now)
	if !entry.Blocked || entry.Tokens == nil || *entry.Tokens != 2000 || entry.ResetAt == nil || !entry.ResetAt.Equal(until) || entry.live(until).Blocked {
		t.Fatal("wrong quota window")
	}
}

type localCatalog func(*http.Request) (*http.Response, error)

func (f localCatalog) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLocalRuntimeDiscovery(t *testing.T) {
	for kind, addr := range map[string]string{"lmstudio": "http://127.0.0.1:1234/v1/models", "llamacpp": "http://127.0.0.1:8080/v1/models"} {
		calls := 0
		client := &http.Client{Transport: localCatalog(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != addr || r.Method != "GET" || r.Header.Get("Authorization") != "" {
				t.Fatal("unexpected discovery request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"local/one"},{"id":"local/one"},{"id":"model:cloud"},{"id":""}]}`))}, nil
		})}
		names, err := discoverRuntime(t.Context(), client, kind)
		if err != nil || len(names) != 1 || names[0] != "local/one" {
			t.Fatal("discovery", names, err)
		}
		if _, err = discoverRuntime(t.Context(), client, "arbitrary"); err == nil || calls != 1 {
			t.Fatal("unknown runtime contacted a network")
		}
		if _, err = (ModelInput{Kind: kind, BaseURL: "https://example.com/v1", Model: "remote"}).validate(); err == nil {
			t.Fatal("local discovery kind allowed a hosted destination")
		}
	}
}
