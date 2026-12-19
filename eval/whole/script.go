package whole

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"

	"llmr.local/eval"
	"llmr.local/eval/code"
	"llmr.local/internal/chat"
)

var controls = []struct {
	id, expected string
	edits, turns int
}{
	{"repeat-edit", "duplicate", 1, 3},
	{"lost-confirmation", "interrupted", 1, 3},
	{"invalid-edit", "invalid", 0, 2},
}

type scriptReply struct {
	text, tool, id, args string
	partial              bool
}

// Script serves only finite public fixtures. A new instance belongs to
// one isolated run. Neither helper accepts URLs from the browser.
type Script struct {
	replies map[string]scriptReply
	fault   atomic.Int32
	calls   atomic.Int32
}

func NewScript() *Script {
	s := &Script{replies: map[string]scriptReply{}}
	for _, t := range suite() {
		answer := t.Example
		if t.ID == "code-04" || t.ID == "invoice-07" {
			answer = t.Wrong
		}
		if t.Family == "invoice" {
			s.add([]message{textMessage("user", t.Messages[0].Content)}, scriptReply{text: answer})
			continue
		}
		path, source, issue := code.Source(t.ID)
		history := []message{textMessage("system", codeInstruction), textMessage("user", fmt.Sprintf("Issue: %s\n\nFile: %s", issue, path))}
		read := scriptReply{tool: "read_file", id: "read_1", args: "{}"}
		edit := scriptReply{tool: "replace_return", id: "edit_1", args: answer}
		s.add(history, read)
		history = appendToolResponse(history, chat.Result{ToolID: read.id, ToolName: read.tool, ToolArgs: read.args}, source)
		s.add(history, edit)
		history = appendToolResponse(history, chat.Result{ToolID: edit.id, ToolName: edit.tool, ToolArgs: edit.args}, "Edit applied.")
		s.add(history, scriptReply{text: "Done."})
	}
	return s
}

func (s *Script) add(history []message, reply scriptReply) {
	raw, _ := json.Marshal(history)
	s.replies[string(raw)] = reply
}

func (s *Script) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req request
	if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req) != nil ||
		!req.Stream || !req.StreamOptions["include_usage"] || req.Model != "script" {
		w.WriteHeader(400)
		return
	}
	raw, _ := json.Marshal(req.Messages)
	reply, ok := s.replies[string(raw)]
	if !ok || reply.tool != "" && (len(req.Tools) != 1 || req.Tools[0].Function.Name != reply.tool) {
		w.WriteHeader(422)
		return
	}
	s.calls.Add(1)
	switch s.fault.Load() {
	case 1:
		if len(req.Messages) == 6 {
			reply = scriptReply{tool: "replace_return", id: "edit_2", args: req.Messages[4].ToolCalls[0].Function.Arguments}
		}
	case 2:
		if len(req.Messages) == 6 {
			reply = scriptReply{text: "Ed", partial: true}
		}
	case 3:
		if len(req.Messages) == 4 {
			reply.args = `{"replacement":"unsupported()"}`
		}
	}
	reply.send(w)
}

func (s scriptReply) send(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(delta map[string]any, finish string) {
		b, _ := json.Marshal(delta)
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", b, finish)
	}
	event(map[string]any{"role": "assistant", "content": ""}, "null")
	if s.tool != "" {
		// Split arguments to ensure that a partial edit cannot execute.
		event(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": s.id, "type": "function", "function": callFunction{s.tool, s.args[:1]}}}}, "null")
		event(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]string{"arguments": s.args[1:]}}}}, "null")
		event(map[string]any{}, `"tool_calls"`)
	} else {
		event(map[string]any{"content": s.text}, "null")
		if s.partial {
			return
		}
		event(map[string]any{}, `"stop"`)
	}
	io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":200,\"completion_tokens\":32}}\n\ndata: [DONE]\n\n")
}

// Demonstrate executes the exact same client and grader as Live. The caller
// provisions the two temporary loopback listeners and the gateway credential.
func (s *Script) Demonstrate(ctx context.Context, via, direct, key string) (Report, error) {
	capMicro := int64(1_000_000)
	in, out := 1., 3.
	c := eval.Config{FirstMS: 2000, TotalMS: 15000, MaxOutput: 512, Cap: &capMicro, Models: []eval.Model{
		{Name: "LLMR", Model: "auto", Base: via, InputRate: &in, OutputRate: &out},
		{Name: "Direct", Model: "script", Base: direct, InputRate: &in, OutputRate: &out},
	}}
	p, err := Preview(c)
	if err != nil {
		return Report{}, err
	}
	var clients [2]*chat.HTTP
	for i, m := range c.Models {
		auth := ""
		if i == 0 {
			auth = key
		}
		clients[i], err = chat.NewHTTP(m.Base, auth)
		if err != nil {
			return Report{}, err
		}
		defer clients[i].Close()
	}
	r := run(ctx, c, p, clients, true)
	if r.Stopped != "" {
		return Report{}, errors.New("the local comparison could not finish")
	}
	for i, check := range controls {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		s.fault.Store(int32(i + 1))
		result, stop := execute(ctx, c, c.Models[0], code.Tasks()[0], clients[0].WithSession(rand.Text()))
		if stop != "" {
			return Report{}, errors.New("local recovery check stopped")
		}
		r.Checks = append(r.Checks, Check{ID: check.id, Result: result})
	}
	s.fault.Store(0)
	r.summarize()
	expected := r.Candidate.Calls + r.Baseline.Calls
	for _, check := range r.Checks {
		expected += len(check.Result.Turns)
	}
	if int(s.calls.Load()) != expected {
		return Report{}, errors.New("local request count did not match the tool history")
	}
	return r, ctx.Err()
}
