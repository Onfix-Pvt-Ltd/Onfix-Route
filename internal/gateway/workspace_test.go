package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type workspaceTransport func(*http.Request) (int, string)

func (fn workspaceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, raw := fn(r)
	mime := "application/json"
	if strings.HasPrefix(raw, "event:") {
		mime = "text/event-stream"
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw)), Request: r, Header: http.Header{"Content-Type": {mime}}}, nil
}

const wsPath = "/admin/workspace"
const fixtureKey = "test-only-secret-998"

func catalogFor(t *testing.T, f *fixture, provider string) []workspaceItem {
	t.Helper()
	raw := f.send(wsPath, f.admin, nil, 200)
	var view struct{ Models []workspaceItem }
	if json.Unmarshal([]byte(raw), &view) != nil || strings.Contains(raw, fixtureKey) {
		t.Fatal("invalid catalog or exposed secret")
	}
	var out []workspaceItem
	for _, m := range view.Models {
		if m.Provider == provider {
			out = append(out, m)
		}
	}
	return out
}
func askItem(m workspaceItem) object {
	return object{"id": m.ID, "revision": m.Revision, "messages": []chatTurn{{"user", "private-test-content-883"}}}
}
func TestWorkspaceCatalogAndChat(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	var phase, requests atomic.Int32
	f.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		requests.Add(1)
		if r.URL.Host != "generativelanguage.googleapis.com" || r.URL.Scheme != "https" || strings.Contains(r.URL.String(), fixtureKey) {
			t.Error("incorrect origin or key in URL")
		}
		if r.Method == "GET" && r.URL.Path == "/v1beta/models" && r.Header.Get("x-goog-api-key") == fixtureKey {
			switch phase.Load() {
			case 1:
				return 200, `{"models":[{"name":"models/b","displayName":"New","supportedGenerationMethods":["generateContent"]}]}`
			case 2:
				return 400, `{"error":{"message":"Your credit balance is too low. test-only-secret-998"}}`
			}
			if r.URL.Query().Get("pageToken") == "page2" {
				return 200, `{"models":[{"name":"models/a","supportedGenerationMethods":["generateContent"]}]}`
			}
			return 200, `{"models":[{"name":"models/a","displayName":"Model A","supportedGenerationMethods":["generateContent"]},{"name":"models/image","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"page2"}`
		}
		if r.URL.Path != "/v1beta/openai/chat/completions" || r.Header.Get("Authorization") != "Bearer "+fixtureKey {
			t.Error("incorrect chat destination")
		}
		var in struct {
			Model    string
			Messages []chatTurn
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Messages) != 1 || in.Model != "a" {
			t.Error("incorrect upstream request")
		}
		return 200, `{"choices":[{"index":0,"message":{"role":"assistant","content":"private-test-reply-884"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`
	})
	f.send(wsPath, "", nil, 401)
	f.send(wsPath, f.store.key, nil, 401)
	f.send(wsPath+"/connect", f.admin, object{"provider": "gemini", "secret": fixtureKey}, 409)
	f.send(wsPath+"/connect", f.admin, object{"provider": "unknown", "secret": fixtureKey}, 409)
	f.send(wsPath+"/connect", f.admin, object{"provider": "chatgpt", "secret": fixtureKey}, 409)
	demo := catalogFor(t, f, "demo")[0]
	if !strings.Contains(f.send(wsPath+"/send", f.admin, askItem(demo), 200), "simulated") {
		t.Fatal("missing demo")
	}
	if requests.Load() != 0 {
		t.Fatal("hosted traffic before enabling")
	}
	f.send("/admin/policy", f.admin, object{"local_only": false}, 200)
	f.send(wsPath+"/connect", f.admin, object{"provider": "gemini", "secret": fixtureKey, "auto": true}, 200)
	items := catalogFor(t, f, "gemini")
	if len(items) != 1 || items[0].Label != "Model A" || items[0].Status != "discovered" || requests.Load() != 2 {
		t.Fatal(items)
	}
	m := items[0]
	f.send(wsPath+"/favorite", f.admin, object{"id": m.ID}, 200)
	f.send(wsPath+"/add", f.admin, object{"id": m.ID, "revision": m.Revision}, 200)
	f.send(wsPath+"/add", f.admin, object{"id": m.ID, "revision": m.Revision}, 409)
	s := f.state()
	if len(s.Models) != 2 || s.Models[1].Verified || !s.Models[1].HasKey || s.Pinned != "demo" || s.Models[1].Kind != "gemini" {
		t.Fatal("gateway link")
	}
	invalid := askItem(m)
	invalid["revision"] = "old"
	f.send(wsPath+"/send", f.admin, invalid, 409)
	invalid = askItem(m)
	invalid["tools"] = []object{{"name": "unsafe"}}
	f.send(wsPath+"/send", f.admin, invalid, 409)
	invalid = askItem(m)
	invalid["messages"] = []chatTurn{{"system", "no"}}
	f.send(wsPath+"/send", f.admin, invalid, 409)
	if !strings.Contains(f.send(wsPath+"/send", f.admin, askItem(m), 200), "private-test-reply-884") {
		t.Fatal("reply missing")
	}
	current := catalogFor(t, f, "gemini")[0]
	if current.Status != "ready" || !current.Favorite || f.state().Pinned != "demo" || requests.Load() != 3 {
		t.Fatal(current)
	}
	phase.Store(2)
	err := f.send(wsPath+"/refresh", f.admin, object{"provider": "gemini"}, 409)
	if strings.Contains(err, fixtureKey) || !strings.Contains(err, "credits") || catalogFor(t, f, "gemini")[0].ID != m.ID {
		t.Fatal("unsafe refresh")
	}
	phase.Store(1)
	f.send(wsPath+"/refresh", f.admin, object{"provider": "gemini"}, 200)
	rows := catalogFor(t, f, "gemini")
	if len(rows) != 2 || !rows[0].Fresh || rows[1].Status != "unavailable" || !f.state().Models[1].NeedsKey {
		t.Fatal(rows)
	}
	f.send(wsPath+"/send", f.admin, askItem(m), 409)
	f.send("/admin/policy", f.admin, object{"local_only": true}, 200)
	f.send(wsPath+"/refresh", f.admin, object{"provider": "gemini"}, 409)
	f.send(wsPath+"/send", f.admin, askItem(rows[0]), 409)
	if requests.Load() != 5 {
		t.Fatal("unexpected traffic", requests.Load())
	}
	f.close()
	f.close = nil
	db, errRead := os.ReadFile(filepath.Join(dir, "gateway.sqlite"))
	if errRead != nil || strings.Contains(string(db), fixtureKey) || strings.Contains(string(db), "private-test-") {
		t.Fatal("stored workspace content or key")
	}
	restart := setup(t, dir)
	f = restart
	f.send("/admin/policy", f.admin, object{"local_only": false}, 200)
	if catalogFor(t, f, "gemini")[0].Status != "blocked" {
		t.Fatal("session key survived restart")
	}
	f.send(wsPath+"/disconnect", f.admin, object{"provider": "gemini"}, 200)
	if len(catalogFor(t, f, "gemini")) != 0 {
		t.Fatal("disconnect failed")
	}
}

func TestWorkspaceProtectedCredentials(t *testing.T) {
	if !vaultSupported {
		t.Skip("Windows vault")
	}
	dir := t.TempDir()
	f := setup(t, dir)
	f.send("/admin/policy", f.admin, object{"local_only": false}, 200)
	fake := workspaceTransport(func(r *http.Request) (int, string) {
		if r.Header.Get("x-api-key") != fixtureKey || r.URL.Host != "api.anthropic.com" || r.Header.Get("anthropic-version") != messagesVersion {
			t.Error("credential binding error")
		}
		if r.Method == "POST" {
			return 400, `{"error":{"message":"Your credit balance is too low test-only-secret-998."}}`
		}
		return 200, `{"data":[{"id":"claude-x","display_name":"Example Claude"}]}`
	})
	f.hosted.Transport = fake
	f.send(wsPath+"/connect", f.admin, object{"provider": "anthropic", "secret": fixtureKey, "remember": true}, 200)
	item := catalogFor(t, f, "anthropic")[0]
	f.send(wsPath+"/add", f.admin, object{"id": item.ID, "revision": item.Revision}, 200)
	f.close()
	f.close = nil
	db, err := os.ReadFile(filepath.Join(dir, "gateway.sqlite"))
	if err != nil || strings.Contains(string(db), fixtureKey) {
		t.Fatal("plaintext credential")
	}
	restart := setup(t, dir)
	restart.hosted.Transport = fake
	if !restart.state().Models[1].HasKey {
		t.Fatal("credential not restored")
	}
	text := restart.send(wsPath+"/send", restart.admin, askItem(item), 502)
	if !strings.Contains(text, "credits") || strings.Contains(text, fixtureKey) {
		t.Fatal("wrong diagnostic")
	}
	restart.send(wsPath+"/disconnect", restart.admin, object{"provider": "anthropic"}, 200)
	if !restart.state().Models[1].NeedsKey {
		t.Fatal("linked key survived disconnect")
	}
	restart.send(wsPath+"/connect", restart.admin, object{"provider": "anthropic", "secret": fixtureKey}, 200)
	restart.send(wsPath+"/send", restart.admin, askItem(item), 409)
	if restart.state().Models[1].HasKey {
		t.Fatal("a new account inherited the old route")
	}
}

func TestWorkspaceLocalAndBudget(t *testing.T) {
	f := setup(t, t.TempDir())
	var calls atomic.Int32
	f.local.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		calls.Add(1)
		if r.Method == "GET" && r.URL.String() == "http://127.0.0.1:11434/api/tags" {
			return 200, `{"models":[{"name":"reviewer"},{"name":"private:cloud"}]}`
		}
		if r.Header.Get("Authorization") != "" || r.URL.String() != "http://127.0.0.1:11434/v1/chat/completions" {
			t.Error("unexpected local request")
		}
		return 200, `{"choices":[{"index":0,"message":{"content":"local ok"},"finish_reason":"stop"}]}`
	})
	f.send(wsPath+"/connect", f.admin, object{"provider": "ollama"}, 200)
	rows := catalogFor(t, f, "ollama")
	if len(rows) != 1 || !rows[0].Local {
		t.Fatal(rows)
	}
	f.send(wsPath+"/send", f.admin, askItem(rows[0]), 200)
	rate := 10.0
	id := f.add(ModelInput{Kind: "custom", BaseURL: "http://127.0.0.1:11434/v1", Model: "reviewer", InputRate: &rate, OutputRate: &rate, BudgetUSD: .0001, OutputLimit: 100})
	markResponseReady(t, f, id)
	resp := f.send(wsPath+"/send", f.admin, askItem(catalogFor(t, f, "saved")[0]), 409)
	if !strings.Contains(resp, "budget") || calls.Load() != 2 {
		t.Fatal(resp)
	}
}
