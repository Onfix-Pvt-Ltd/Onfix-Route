// Package agentbridge delivers one approved task and receives one explicit
// handoff from a native coding session through its stdio MCP child.
package agentbridge

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"llmr.local/internal/collab"
	"llmr.local/internal/discussion"
)

const maxTextBytes = 4 * 8000
const maxSummaryRunes = 2000

func safeText(s string) bool {
	return len(s) <= maxTextBytes && discussion.SafeReply(s) && collab.SafeTransfer(s)
}

type Bridge struct {
	attachment []byte
	endpoint   string
	secret     string
	brief      string
	ctx        context.Context
	cancel     context.CancelFunc
	server     *http.Server
	result     chan string
	picked     chan struct{}

	mu        sync.Mutex
	pickedUp  bool
	submitted bool
}

func New(ctx context.Context, brief string) (*Bridge, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input := collab.Input(ctx)
	if !safeText(brief) && !(input.Extended && discussion.SafeBrief(brief) && collab.SafeTransfer(brief)) {
		return nil, errors.New("task brief exceeds the text limit or contains restricted text")
	}
	var payload []byte
	if input.Extended || len(input.Images) > 0 {
		if err := collab.ValidatePictures(input.Images); err != nil {
			return nil, err
		}
		payload, _ = json.Marshal(taskEnvelope{Brief: brief, Images: input.Images})
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, errors.New("could not create turn credential")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("could not open local turn listener")
	}
	ctx, cancel := context.WithCancel(ctx)
	b := &Bridge{
		attachment: payload,
		endpoint:   ln.Addr().String(), secret: "llmr_" + hex.EncodeToString(key[:]),
		brief: brief, ctx: ctx, cancel: cancel,
		result: make(chan string, 1), picked: make(chan struct{}),
	}
	b.server = &http.Server{
		Handler: http.HandlerFunc(b.handle), ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second,
		MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0),
	}
	go b.server.Serve(ln)
	context.AfterFunc(ctx, func() { b.server.Close() })
	return b, nil
}

func (b *Bridge) Endpoint() string          { return b.endpoint }
func (b *Bridge) Secret() string            { return b.secret }
func (b *Bridge) Result() <-chan string     { return b.result }
func (b *Bridge) PickedUp() <-chan struct{} { return b.picked }
func (b *Bridge) Close() {
	b.cancel()
	b.server.Close()
}

func (b *Bridge) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.Host != b.endpoint || r.URL.IsAbs() ||
		len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 1 ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+b.secret)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTextBytes))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.submitted || b.ctx.Err() != nil {
		w.WriteHeader(http.StatusGone)
		return
	}
	switch r.RequestURI {
	case "/task":
		if len(data) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data := b.attachment
		if data == nil {
			data = []byte(b.brief)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if _, err := w.Write(data); err == nil && http.NewResponseController(w).Flush() == nil && !b.pickedUp {
			b.pickedUp = true
			close(b.picked)
		}
	case "/result":
		summary := string(data)
		if !b.pickedUp || !safeSummary(summary, b.secret) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b.submitted = true
		w.WriteHeader(http.StatusNoContent)
		// Flush before waking the owner, who may immediately close the turn.
		http.NewResponseController(w).Flush()
		b.result <- summary
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func safeSummary(text, secret string) bool {
	return utf8.RuneCountInString(text) <= maxSummaryRunes && safeText(text) && !strings.Contains(text, secret)
}
