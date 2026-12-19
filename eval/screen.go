// Package eval runs the phase-one screen. The loopback controls exercise the
// grading path and the model evaluation path separately. Controls never enter
// quality or savings estimates.
package eval

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	"llmr.local/eval/code"
	"llmr.local/eval/extract"
	"llmr.local/eval/fixture"
	"llmr.local/internal/chat"
)

func tasks() []fixture.Task {
	a := extract.Tasks()
	return append(append(a[:12:12], code.Tasks()...), a[12:]...)
}

type request struct {
	Model     string            `json:"model"`
	Messages  []fixture.Message `json:"messages"`
	Stream    bool              `json:"stream"`
	Options   map[string]bool   `json:"stream_options"`
	MaxTokens int               `json:"max_tokens"`
}

func body(t fixture.Task, model string, limit int) []byte {
	// Build from an explicit allowlist. Never serialize Task or any grade key.
	b, err := json.Marshal(request{model, t.Messages, true, map[string]bool{"include_usage": true}, limit})
	if err != nil {
		panic(err)
	}
	return b
}

type Control struct {
	ID       string      `json:"task"`
	Family   string      `json:"family"`
	Passed   bool        `json:"passed"`
	Expected string      `json:"expected"`
	Attempts int         `json:"attempts"`
	Positive *chat.Trace `json:"positive,omitempty"`
	Negative *chat.Trace `json:"negative,omitempty"`
}

type Controls struct {
	Version     string         `json:"suite"`
	Destination string         `json:"destination"`
	Families    map[string]int `json:"family_counts"`
	Passed      int            `json:"checks_passed"`
	Rejected    int            `json:"wrong_answers_rejected"`
	Accepted    int            `json:"correct_answers_accepted"`
	Recovery    int            `json:"recovery_passed"`
	Rows        []Control      `json:"tasks"`
}

type oracleReply struct {
	text   string
	outage bool
}

// controlServer replays prepared answers only for the exact expected upstream
// request. A hidden-test leak or altered message history breaks the lookup.
type controlServer struct {
	replies  map[[32]byte]oracleReply
	attempts atomic.Int64
}

func (s *controlServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.attempts.Add(1)
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	expected, ok := s.replies[sha256.Sum256(raw)]
	if err != nil || !ok || r.URL.Path != "/v1/chat/completions" || r.Method != "POST" {
		w.WriteHeader(400)
		return
	}
	if expected.outage {
		w.WriteHeader(503)
		return
	}
	b, _ := json.Marshal(expected.text)
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`+"\n\n")
	w.(http.Flusher).Flush()
	fmt.Fprintf(w, `data: {"choices":[{"index":0,"delta":{"content":%s},"finish_reason":"stop"}]}`+"\n\n", b)
	io.WriteString(w, "data: [DONE]\n\n")
}

var errMissingTool = errors.New("required tool unavailable")

func submit(ctx context.Context, client chat.Transport, t fixture.Task, model string, limit int, tools map[string]bool) chat.Result {
	if t.RequiredTool != "" && !tools[t.RequiredTool] {
		return chat.Result{Err: errMissingTool}
	}
	return chat.Run(ctx, client, body(t, model, limit), false)
}

func complete(r chat.Result) bool {
	return r.Err == nil && r.Done && r.Finish == "stop" && r.Text != "" && r.ToolID == "" && r.ToolName == "" && r.ToolArgs == ""
}

func RunControls(ctx context.Context) (Controls, error) {
	suite := tasks()
	s := &controlServer{replies: map[[32]byte]oracleReply{}}
	for _, t := range suite {
		if t.Fault == "missing_tool" {
			continue
		}
		s.replies[sha256.Sum256(body(t, "correct", 512))] = oracleReply{t.Example, t.Fault == "outage"}
		if t.Grade != nil {
			s.replies[sha256.Sum256(body(t, "incorrect", 512))] = oracleReply{text: t.Wrong}
		}
	}
	server := httptest.NewServer(s)
	defer server.Close()
	c := Controls{Version: "phase1-v1", Destination: server.URL + "/v1/chat/completions", Families: map[string]int{}}
	client, err := chat.NewHTTP(server.URL+"/v1", "")
	if err != nil {
		return c, err
	}
	defer client.Close()
	for _, t := range suite {
		if ctx.Err() != nil {
			return c, ctx.Err()
		}
		c.Families[t.Family]++
		row := Control{ID: t.ID, Family: t.Family}
		before := s.attempts.Load()
		clock, cancel := context.WithTimeout(ctx, 5*time.Second)
		good := submit(clock, client, t, "correct", 512, nil)
		row.Positive = &good.Trace
		switch t.Fault {
		case "missing_tool":
			row.Expected = "refuse before dispatch"
			row.Positive = nil
			row.Passed = errors.Is(good.Err, errMissingTool) && s.attempts.Load() == before
		case "outage":
			row.Expected = "surface 503 without retry"
			row.Passed = errors.Is(good.Err, chat.HTTPError(503)) && !good.Done && s.attempts.Load() == before+1
		default:
			row.Expected = "accept correct and reject plausible error"
			bad := submit(clock, client, t, "incorrect", 512, nil)
			row.Negative = &bad.Trace
			accepted := complete(good) && t.Grade(good.Text) == nil
			rejected := complete(bad) && t.Grade(bad.Text) != nil
			if accepted {
				c.Accepted++
			}
			if rejected {
				c.Rejected++
			}
			row.Passed = accepted && rejected && s.attempts.Load() == before+2
		}
		cancel()
		row.Attempts = int(s.attempts.Load() - before)
		if row.Passed {
			c.Passed++
			if t.Fault != "" {
				c.Recovery++
			}
		}
		c.Rows = append(c.Rows, row)
	}
	if c.Passed != 30 || len(c.Rows) != 30 {
		return c, errors.New("offline control failed")
	}
	return c, nil
}
