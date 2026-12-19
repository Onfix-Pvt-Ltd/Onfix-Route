// Package transport compares a native HTTP client and an optional SDK against
// the same instrumented, in-process streaming server.
package transport

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
)

type probe struct {
	name                            string
	request                         []byte
	want                            map[string]any
	attempts, wireBytes             atomic.Int64
	badWire, renamedLimit, canceled atomic.Bool
}

const schema = `{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"],"additionalProperties":false}`

func newProbe(name string, size int) *probe {
	extra := ""
	switch name {
	case "schema":
		extra = `,"response_format":{"type":"json_schema","json_schema":{"name":"answer","strict":true,"schema":` + schema + `}}`
	case "tool":
		extra = `,"tools":[{"type":"function","function":{"name":"record","description":"Record an integer","strict":true,"parameters":` + schema + `}}],"tool_choice":"required","parallel_tool_calls":false`
	}
	req := `{"model":"` + name + `","messages":[{"role":"user","content":"PAD"}],"stream":true,"stream_options":{"include_usage":true},"max_tokens":64` + extra + `}`
	p := &probe{name: name, request: []byte(strings.Replace(req, "PAD", strings.Repeat("x", size-len(req)+3), 1))}
	if err := json.Unmarshal(p.request, &p.want); err != nil {
		panic(err)
	}
	return p
}

// The stub accepts both cap spellings. Record any translation so results do
// not imply compatibility with a server that only supports max_tokens.
func (p *probe) check(r *http.Request, body []byte, got map[string]any) {
	p.attempts.Add(1)
	p.wireBytes.Store(int64(len(body)))
	if cap, ok := got["max_completion_tokens"]; ok {
		if _, both := got["max_tokens"]; both {
			p.badWire.Store(true)
		}
		got["max_tokens"] = cap
		p.renamedLimit.Store(true)
	}
	if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
		p.badWire.Store(true)
	}
	for key, want := range p.want {
		if !reflect.DeepEqual(got[key], want) {
			p.badWire.Store(true)
		}
	}
}

type stub struct {
	probes  map[string]*probe
	unknown atomic.Int64
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	var req map[string]any
	if err != nil || json.Unmarshal(body, &req) != nil {
		s.unknown.Add(1)
		w.WriteHeader(400)
		return
	}
	name, _ := req["model"].(string)
	p := s.probes[name]
	if p == nil {
		s.unknown.Add(1)
		w.WriteHeader(400)
		return
	}
	p.check(r, body, req)
	if name == "outage" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"message":"offline","type":"unavailable"}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	flush := w.(http.Flusher).Flush
	event := func(delta, finish string) {
		fmt.Fprintf(w, "data: "+`{"id":"chatcmpl-test","created":123,"object":"chat.completion.chunk","model":"%s","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`+"\n\n", name, delta, finish)
		flush()
	}
	event(`{"role":"assistant","content":""}`, "null")
	if name == "delayed" {
		time.Sleep(35 * time.Millisecond)
	}
	reason := `"stop"`
	switch name {
	case "tool":
		event(`{"tool_calls":[{"index":0,"type":"function","id":"call_1","function":{"name":"record","arguments":"{\"value\":"}}]}`, "null")
		event(`{"tool_calls":[{"index":0,"function":{"arguments":"7}"}}]}`, "null")
		reason = `"tool_calls"`
	case "schema":
		event(`{"content":"{\"value\":7}"}`, "null")
	case "disconnect":
		event(`{"content":"first"}`, "null")
		select {
		case <-r.Context().Done():
			p.canceled.Store(true)
		case <-time.After(1200 * time.Millisecond):
		}
		return
	case "cut":
		event(`{"content":"partial"}`, "null")
		return
	default:
		event(`{"content":"ok"}`, "null")
	}
	event("{}", reason)
	if name == "missing_terminal" {
		return
	}
	// Separate usage chunk, split across writes. The end marker is mandatory.
	usage := fmt.Sprintf(`data: {"id":"chatcmpl-test","created":123,"object":"chat.completion.chunk","model":"%s","choices":[],"usage":{"prompt_tokens":31,"completion_tokens":7,"total_tokens":38}}`+"\n\ndata: [DONE]\n\n", name)
	if name == "missing_done" {
		usage = strings.TrimSuffix(usage, "data: [DONE]\n\n")
	}
	split := strings.IndexByte(usage, ':') + 2
	io.WriteString(w, usage[:split])
	flush()
	io.WriteString(w, usage[split:])
}
