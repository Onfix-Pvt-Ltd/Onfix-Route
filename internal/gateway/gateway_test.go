package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/pkg/route"
)

type fixture struct {
	*Gateway
	t     *testing.T
	c     *http.Client
	close func()
}

func setup(t *testing.T, dir string) *fixture {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	g, err := Open(dir, srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = g
	srv.Start()
	jar, _ := cookiejar.New(nil)
	c := srv.Client()
	c.Jar = jar
	c.Timeout = 5 * time.Second
	f := &fixture{g, t, c, func() { srv.Close(); g.Close() }}
	t.Cleanup(func() {
		if f.close != nil {
			f.close()
		}
	})
	return f
}
func (f *fixture) send(path, key string, data any, status int, headers ...string) string {
	f.t.Helper()
	method := "GET"
	if data != nil {
		method = "POST"
	}
	b, _ := json.Marshal(data)
	req, _ := http.NewRequest(method, f.base+path, strings.NewReader(string(b)))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	res, err := f.c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	content, _ := io.ReadAll(res.Body)
	if res.StatusCode != status {
		f.t.Fatalf("%s expected %d got %d %s", path, status, res.StatusCode, content)
	}
	if path == "/v1/chat/completions" && status == 200 && res.Header.Get("X-LLMR-Decision-ID") == "" {
		f.t.Fatal("missing receipt ID")
	}
	return string(content)
}
func (f *fixture) state() State {
	f.t.Helper()
	b := f.send("/admin/state", f.admin, nil, 200)
	var s State
	if err := json.Unmarshal([]byte(b), &s); err != nil || s.Pinned == "" {
		f.t.Fatal(err, b)
	}
	return s
}
func (f *fixture) add(in ModelInput) string {
	b := f.send("/admin/models", f.admin, in, 200)
	var m route.Model
	if err := json.Unmarshal([]byte(b), &m); err != nil || m.ID == "" {
		f.t.Fatal(err, b)
	}
	return m.ID
}
func chatBody(stream bool) object {
	return object{"model": "auto", "messages": []object{{"role": "user", "content": "private-needle-test"}}, "stream": stream}
}
func TestAuthAndDemo(t *testing.T) {
	f := setup(t, t.TempDir())
	f.send("/v1/models", "", nil, 401)
	f.send("/v1/models", f.admin, nil, 401)
	f.send("/llmr/v1/plan", "", chatBody(true), 401)
	f.send("/admin/state", f.store.key, nil, 401)
	f.send("/admin/login", "", object{"token": f.admin}, 403, "Origin", "https://external.invalid")
	f.send("/admin/key", f.admin, nil, 403, "Host", "alias.invalid")
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send("/admin/state", "", nil, 200)
	f.send("/v1/models", "", nil, 401)
	f.send("/admin/logout", "", object{}, 200)
	f.send("/admin/state", "", nil, 401)
	d := f.send("/llmr/v1/plan", f.store.key, chatBody(true), 200)
	if !strings.Contains(d, "Simulated") || len(f.state().Receipts) != 0 {
		t.Fatal(d)
	}
	f.send("/admin/chat", f.admin, chatBody(true), 400, "X-LLMR-Expected-Model", "stale")
	f.send("/v1/chat/completions", f.store.key, object{"model": "auto", "messages": []object{{"role": "user"}}, "tools": []object{{"type": "function"}}}, 400)
	b := f.send("/v1/chat/completions", f.store.key, chatBody(false), 200)
	if !strings.Contains(b, "simulated") || strings.Contains(b, "private-needle") {
		t.Fatal("invalid demo")
	}
	s := f.state()
	if len(s.Receipts) != 3 || !s.Receipts[0].Demo || s.Receipts[0].Attempts != 0 || s.Receipts[1].Status != "blocked" {
		t.Fatal(s)
	}
	f.send("/admin/clear", f.admin, object{}, 200)
	if len(f.state().Receipts) != 0 {
		t.Fatal("clear failed")
	}
}

func reply(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"private-output-ready"},"finish_reason":"stop"}]}`+"\n\n")
	io.WriteString(w, "data: "+`{"choices":[],"usage":{"prompt_tokens":13,"completion_tokens":5}}`+"\n\ndata: [DONE]\n\n")
}
func TestPinVerifyUsageRestartUndo(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	var n atomic.Int64
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		var req input
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "mine" || r.Header.Get("Authorization") != "Bearer private-provider" || r.URL.Path != "/v1/chat/completions" {
			t.Error("provider request mismatch")
		}
		if req.Stream {
			reply(w)
		} else {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"private-output-ready"},"finish_reason":"stop"}]}`)
		}
	}))
	defer stub.Close()
	cost := 2.0
	key := "private-provider"
	in := ModelInput{Model: "mine", Kind: "custom", BaseURL: stub.URL + "/v1", Secret: &key, InputRate: &cost, OutputRate: &cost}
	id := f.add(in)
	cmd := object{"id": id}
	f.send("/admin/pin", f.admin, cmd, 409)
	f.send("/admin/preview", f.admin, chatBody(true), 200)
	if n.Load() != 0 {
		t.Fatal("unexpected inference")
	}
	f.send("/admin/verify", f.admin, cmd, 200)
	if f.state().Pinned != "demo" {
		t.Fatal("verification changed pin")
	}
	f.send("/admin/pin", f.admin, cmd, 200)
	plan := f.send("/llmr/v1/plan", f.store.key, chatBody(true), 200)
	if !strings.Contains(plan, "mine") || n.Load() != 1 {
		t.Fatal(plan)
	}
	f.send("/v1/chat/completions", f.store.key, chatBody(false), 200)
	f.send("/v1/chat/completions", f.store.key, chatBody(true), 200)
	if n.Load() != 3 {
		t.Fatal("unplanned retries")
	}
	s := f.state()
	if len(s.Receipts) != 3 || s.Receipts[0].Cost == nil || *s.Receipts[0].Cost != 0.000036 || s.Receipts[1].Known || s.Receipts[1].Cost != nil {
		t.Fatal(s)
	}
	if strings.Contains(f.send("/admin/state", f.admin, nil, 200), "private-") {
		t.Fatal("sensitive data in state")
	}
	k := f.store.key
	f.close()
	f.close = nil
	raw, err := os.ReadFile(filepath.Join(dir, "gateway.sqlite"))
	if err != nil || strings.Contains(string(raw), "private-") {
		t.Fatal("private model data on disk")
	}
	f = setup(t, dir)
	if f.store.key != k || f.state().Pinned != id || !f.state().Models[1].NeedsKey {
		t.Fatal("restart lost state or retained temporary credential")
	}
	f.send("/v1/chat/completions", k, chatBody(false), 400)
	f.send("/admin/undo", f.admin, object{}, 200)
	if f.state().Pinned != "demo" || n.Load() != 3 {
		t.Fatal("unexpected dispatch")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostedRequiresConsent(t *testing.T) {
	f := setup(t, t.TempDir())
	var n atomic.Int64
	f.hosted.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		n.Add(1)
		if r.URL.String() != "https://api.openai.com/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("wrong origin or credential")
		}
		w := httptest.NewRecorder()
		reply(w)
		return w.Result(), nil
	})
	t.Setenv("OPENAI_API_KEY", "synthetic")
	id := f.add(ModelInput{Model: "model", Kind: "openai", KeyEnv: "OPENAI_API_KEY", BaseURL: "https://api.openai.com/v1"})
	cmd := object{"id": id}
	f.send("/admin/verify", f.admin, cmd, 409)
	f.send("/admin/pin", f.admin, cmd, 409)
	if n.Load() != 0 {
		t.Fatal("local policy leaked")
	}
	f.send("/admin/policy", f.admin, object{"local_only": false}, 200)
	f.send("/admin/verify", f.admin, cmd, 200)
	f.send("/admin/pin", f.admin, cmd, 200)
	sel, _ := f.selectRoute("")
	ctx, cancel := sel.context(context.Background(), time.Minute)
	defer cancel()
	f.send("/admin/policy", f.admin, object{"local_only": true}, 200)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("pending hosted call still active")
	}
	if f.state().Pinned != "demo" || n.Load() != 1 {
		t.Fatal("policy revocation failed")
	}
}

func TestDestinationsAndBoundedHistory(t *testing.T) {
	f := setup(t, t.TempDir())
	for _, url := range []string{"http://10.0.0.1", "http://localhost.invalid", "https://169.254.169.254", "https://[::ffff:10.0.0.1]", "http://127.0.0.1:0", "https://user@service", "https://service?secret=key", "https://service/../v1"} {
		if _, _, err := normalize(url); err == nil {
			t.Errorf("accepted %s", url)
		}
	}
	f.send("/admin/models", f.admin, ModelInput{Kind: "ollama", Model: "x-cloud", BaseURL: ollamaURL + "/v1"}, 400)
	f.send("/admin/models", f.admin, ModelInput{Kind: "custom", Model: "x", BaseURL: ollamaURL + "/v1", KeyEnv: "PATH"}, 400)
	for i := range 202 {
		f.record(Receipt{ID: fmt.Sprint(i)})
	}
	rows := f.state().Receipts
	if len(rows) != 200 || rows[199].ID != "2" {
		t.Fatal("retention failed")
	}
	if g, err := Open(filepath.Clean(filepath.Dir("unused")), "0.0.0.0:1234"); err == nil {
		g.Close()
		t.Fatal("public listener")
	}
	if g, err := Open(t.TempDir(), net.JoinHostPort("localhost", "1")); err == nil {
		g.Close()
		t.Fatal("DNS name")
	}
}

func TestSingleOwner(t *testing.T) {
	dir := t.TempDir()
	_ = setup(t, dir)
	if other, err := Open(dir, "127.0.0.1:65534"); err == nil {
		other.Close()
		t.Fatal("multiple owners")
	}
}

func TestEditScopesAndErasesTemporaryKeys(t *testing.T) {
	f := setup(t, t.TempDir())
	secret, clear := "ephemeral-value", ""
	m := ModelInput{Kind: "custom", BaseURL: "http://127.0.0.1:8000/v1", Model: "test", Secret: &secret}
	m.ID = f.add(m)
	m.Secret = nil
	m.Label = "New label"
	f.add(m)
	if !f.state().Models[1].HasKey {
		t.Fatal("same endpoint lost credential")
	}
	m.Secret = &clear
	f.add(m)
	if f.state().Models[1].HasKey {
		t.Fatal("explicit removal retained credential")
	}
	m.Secret = &secret
	f.add(m)
	m.Secret = nil
	m.BaseURL = "http://127.0.0.1:8001/v1"
	f.add(m)
	if f.state().Models[1].HasKey {
		t.Fatal("credential followed endpoint change")
	}
}

func TestOllamaOptIn(t *testing.T) {
	f := setup(t, t.TempDir())
	var count atomic.Int32
	f.local.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		count.Add(1)
		if r.Method != "GET" || r.URL.String() != ollamaURL+"/api/tags" {
			t.Error("unexpected probe")
		}
		w := httptest.NewRecorder()
		io.WriteString(w, `{"models":[{"name":"available:latest"},{"name":"not-local-cloud"}]}`)
		return w.Result(), nil
	})
	f.state()
	f.send("/admin/preview", f.admin, chatBody(true), 200)
	if count.Load() != 0 {
		t.Fatal("unsolicited discovery")
	}
	list := f.send("/admin/discover", f.admin, object{}, 200)
	if !strings.Contains(list, "available:latest") || strings.Contains(list, "not-local") || count.Load() != 1 {
		t.Fatal(list)
	}
	if len(f.state().Models) != 1 {
		t.Fatal("automatic registration")
	}
}

func TestFailedVerificationCannotBePinned(t *testing.T) {
	f := setup(t, t.TempDir())
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\n")
	}))
	defer s.Close()
	id := f.add(ModelInput{Kind: "custom", BaseURL: s.URL + "/v1", Model: "broken"})
	f.send("/admin/verify", f.admin, object{"id": id}, 502)
	f.send("/admin/pin", f.admin, object{"id": id}, 409)
	if f.state().Pinned != "demo" || f.state().Receipts[0].Status != "interrupted" {
		t.Fatal("accepted truncated stream")
	}
}
