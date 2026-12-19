package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"

	"llmr.local/internal/chat"
	"llmr.local/internal/connect"
	"llmr.local/pkg/route"
)

// Use a new loopback gateway with no access to the serving gateway's store,
// connection credentials, paths or catalogue. Only Chat Completions is
// exposed on the ephemeral listeners. All request bodies are fixed here.
type practiceSandbox struct {
	dir, file     string
	gateway       *Gateway
	stopGateway   func()
	cedar, willow practiceProvider
	original      route.Profile
	preview       string
}

const sampleEnv = "APP_MODE=sample\nOPENAI_MODEL=original\n"

var errPractice = errors.New("practice verification failed")

type practiceProvider struct {
	id, model, key string
	offline        atomic.Bool
	calls          atomic.Int32
	stop           func()
}

func (p *practiceProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !matches(bearer(r), p.key) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var in input
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil || in.Model != p.model || !in.Stream {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	p.calls.Add(1)
	if p.offline.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":%q}}]}`+"\n\n", p.model)
	w.(http.Flusher).Flush()
	io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":" ready"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":2}}`+"\n\ndata: [DONE]\n\n")
}

// Register through the same validation, verification and catalogue writes
// as a real connection. Read the resulting verified revision before use.
func (p *practiceProvider) add(ctx context.Context, g *Gateway, model string) error {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	p.model, p.key = model, token("fixture_")
	p.stop = serveTestPath(l, p)
	m, err := g.store.put(ModelInput{Kind: "custom", Model: model, Label: model, BaseURL: "http://" + l.Addr().String() + "/v1", Secret: &p.key})
	if err != nil {
		return err
	}
	p.id = m.ID
	raw, _ := json.Marshal(object{"id": m.ID})
	req, err := http.NewRequestWithContext(ctx, "POST", g.base+"/admin/verify", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	g.verify(sink{http.Header{}}, req)
	g.store.mu.RLock()
	defer g.store.mu.RUnlock()
	for _, current := range g.store.cfg.Models {
		if current.ID == p.id && current.Verified && current.Local && current.Revision == m.Revision && p.calls.Load() == 1 {
			return nil
		}
	}
	return errPractice
}

func newPracticeSandbox(ctx context.Context) (*practiceSandbox, error) {
	dir, err := os.MkdirTemp("", "llmr-practice-")
	if err != nil {
		return nil, err
	}
	// macOS may alias /var through a symlink. Resolve the newly created
	// directory before the connection manager checks its parent.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		os.Remove(dir)
		return nil, err
	}
	s := &practiceSandbox{dir: resolved, file: filepath.Join(resolved, ".env")}
	ready := false
	defer func() {
		if !ready {
			s.close()
		}
	}()
	if err := os.WriteFile(s.file, []byte(sampleEnv), 0600); err != nil {
		return nil, err
	}
	link, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g, err := Open(s.dir, link.Addr().String())
	if err != nil {
		link.Close()
		return nil, err
	}
	s.gateway = g
	s.stopGateway = serveTestPath(link, g)
	if err = s.cedar.add(ctx, g, "Cedar"); err != nil {
		return nil, err
	}
	if err = g.change("pin", s.cedar.id, nil); err != nil {
		return nil, err
	}
	s.original = g.store.cfg.Profile
	if !s.original.LocalOnly {
		return nil, errPractice
	}
	s.preview, err = connect.Preview(s.dir, s.file, g.base+"/v1", g.store.key)
	if err != nil {
		return nil, err
	}
	ready = true
	return s, nil
}

func (s *practiceSandbox) close() error {
	for _, stop := range []func(){s.stopGateway, s.cedar.stop, s.willow.stop} {
		if stop != nil {
			stop()
		}
	}
	var err error
	if s.gateway != nil {
		err = s.gateway.Close()
	}
	return errors.Join(err, os.RemoveAll(s.dir))
}

// Confirm the sample file exactly matches the managed fields before the
// client starts. Never dispatch to a URL supplied by a file or participant.
func (s *practiceSandbox) test(ctx context.Context, p *practiceProvider, outage bool) error {
	g := s.gateway
	changed, err := os.ReadFile(s.file)
	expected := "APP_MODE=sample\nOPENAI_MODEL=auto\nOPENAI_BASE_URL=" + g.base + "/v1\nOPENAI_API_KEY=" + g.store.key + "\n"
	if err != nil || string(changed) != expected {
		return errPractice
	}
	plan, err := g.selectRoute("")
	if err != nil || !plan.Local || plan.ID != p.id {
		return errPractice
	}
	client, err := chat.NewHTTP(g.base+"/v1", g.store.key)
	if err != nil {
		return err
	}
	defer client.Close()
	before := p.calls.Load()
	result := chat.Run(ctx, client, []byte(`{"model":"auto","messages":[{"role":"user","content":"Check the sample connection."}],"max_tokens":32,"stream":true,"stream_options":{"include_usage":true}}`), false)
	if p.calls.Load() != before+1 {
		return errPractice
	}
	if outage {
		if !errors.Is(result.Err, chat.HTTPError(503)) {
			return errPractice
		}
	} else if result.Err != nil || !result.Done || result.Finish != "stop" || result.Text != p.model+" ready" {
		return errPractice
	}
	return nil
}

func (s *practiceSandbox) perform(ctx context.Context, action string) error {
	g := s.gateway
	switch action {
	case "connect":
		if _, err := connect.Apply(s.dir, s.file, g.base+"/v1", g.store.key); err != nil {
			return err
		}
		return s.test(ctx, &s.cedar, false)
	case "explain":
		sel, err := g.selectRoute("")
		if err != nil || !sel.Local || sel.ID != s.cedar.id || s.cedar.calls.Load() != 2 {
			return errPractice
		}
		return nil
	case "add":
		if err := s.willow.add(ctx, g, "Willow"); err != nil {
			return err
		}
		s.cedar.offline.Store(true)
		return s.test(ctx, &s.cedar, true)
	case "recover":
		if err := g.change("pin", s.willow.id, nil); err != nil {
			return err
		}
		return s.test(ctx, &s.willow, false)
	case "undo":
		s.cedar.offline.Store(false)
		if err := g.change("undo", "", nil); err != nil {
			return err
		}
		if err := s.test(ctx, &s.cedar, false); err != nil {
			return err
		}
		if _, err := connect.Undo(s.dir, s.file); err != nil {
			return err
		}
		restored, err := os.ReadFile(s.file)
		if err != nil || string(restored) != sampleEnv || g.store.cfg.Profile != s.original {
			return errPractice
		}
		return nil
	}
	return errPractice
}
