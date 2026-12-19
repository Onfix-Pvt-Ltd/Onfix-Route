// Package relay forwards Chat Completions requests to a selected deployment.
// The caller owns authorization, route eligibility, and the upstream client.
package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/providermedia"
)

const (
	maxBuffered = 8 << 20
	maxEvent    = 1 << 20
	maxStream   = 32 << 20
)

type Target struct {
	BaseURL, Model, Key string
	Client              *http.Client
}

// Result describes delivery at the protocol level. A completed response may
// still have been cut short by the model's token limit or be factually wrong.
type Result struct {
	Status        int
	Input, Output int
	UsageKnown    bool
	HasText       bool
	FirstMS       float64
	Completed     bool
	Reason        string
	Finish        string
}

type usage struct {
	Input  *int `json:"prompt_tokens"`
	Output *int `json:"completion_tokens"`
}

type function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type message struct {
	Content   json.RawMessage `json:"content"`
	Refusal   string          `json:"refusal"`
	ToolCalls []struct {
		Index    int      `json:"index"`
		Function function `json:"function"`
	} `json:"tool_calls"`
	FunctionCall *function `json:"function_call"`
}

type choice struct {
	Index   int      `json:"index"`
	Finish  string   `json:"finish_reason"`
	Delta   *message `json:"delta"`
	Message *message `json:"message"`
}

type response struct {
	Choices []choice        `json:"choices"`
	Usage   *usage          `json:"usage"`
	Error   json.RawMessage `json:"error"`
}

func (r response) valid() bool {
	return (len(r.Error) == 0 || bytes.Equal(r.Error, []byte("null"))) &&
		(r.Choices != nil || r.Usage != nil)
}

func (r *Result) recordUsage(u *usage) {
	if u != nil && u.Input != nil && u.Output != nil && *u.Input >= 0 && *u.Output >= 0 {
		r.Input, r.Output, r.UsageKnown = *u.Input, *u.Output, true
	}
}

func (r *Result) recordFinish(finish string) {
	switch finish {
	case "stop", "length", "tool_calls", "function_call", "content_filter":
	default:
		finish = "other"
	}
	switch {
	case r.Finish == "":
		r.Finish = finish
	case r.Finish != finish:
		r.Finish = "multiple"
	}
}

var errInvalid = errors.New("invalid response")

// Forward preserves all request fields except model, which identifies the
// actual deployment. It performs one upstream attempt. Context cancellation
// bounds upstream I/O and closes the upstream body even on an interrupted SSE.
func Forward(ctx context.Context, w http.ResponseWriter, body []byte, target Target) Result {
	start := time.Now()
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	return forwardFields(ctx, w, fields, target, start)
}

// ForwardFields avoids parsing the entire request a second time after
// gateway admission. Only the model field is replaced. Keep the caller's
// canonical fields intact for replay checks and accounting.
func ForwardFields(ctx context.Context, w http.ResponseWriter, fields map[string]json.RawMessage, target Target) Result {
	return forwardFields(ctx, w, maps.Clone(fields), target, time.Now())
}

func forwardFields(ctx context.Context, w http.ResponseWriter, reqFields map[string]json.RawMessage, target Target, start time.Time) Result {
	if deadline, ok := ctx.Deadline(); ok {
		controller := http.NewResponseController(w)
		if controller.SetWriteDeadline(deadline) == nil {
			defer controller.SetWriteDeadline(time.Time{})
		}
	}
	var stream bool
	count := 1
	if reqFields == nil || target.Model == "" || target.Client == nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	if v := reqFields["stream"]; v != nil && json.Unmarshal(v, &stream) != nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	if v := reqFields["n"]; v != nil && json.Unmarshal(v, &count) != nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	if count < 1 || count > 128 {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	reqFields["model"], _ = json.Marshal(target.Model)
	payload, err := json.Marshal(reqFields)
	if err != nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}

	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(target.BaseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return fail(ctx, w, Result{}, 502, "upstream_unreachable")
	}
	upstream.GetBody = nil
	upstream.Header.Set("Content-Type", "application/json")
	upstream.Header.Set("Accept", "application/json")
	if stream {
		upstream.Header.Set("Accept", "text/event-stream")
	}
	if target.Key != "" {
		upstream.Header.Set("Authorization", "Bearer "+target.Key)
	}
	// Preserve the transport and deadlines while preventing implicit redirect
	// requests and cross-provider cookies, even for custom clients.
	client := *target.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Jar = nil
	res, err := client.Do(upstream)
	if err != nil {
		return fail(ctx, w, Result{}, 502, "upstream_unreachable")
	}
	defer func() { res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		status := res.StatusCode
		if status < 400 || status > 599 {
			status = 502
		}
		return fail(ctx, w, Result{}, status, "upstream_http_error")
	}
	if stream {
		if !providermedia.Prepare(res, providermedia.SSE) {
			return fail(ctx, w, Result{}, 502, "invalid_upstream_response")
		}
		return forwardStream(ctx, w, res.Body, count, start)
	}
	if !providermedia.Prepare(res, providermedia.JSON) {
		return fail(ctx, w, Result{}, 502, "invalid_upstream_response")
	}
	return forwardBuffered(ctx, w, res.Body, count, start)
}

func forwardBuffered(ctx context.Context, w http.ResponseWriter, body io.Reader, count int, start time.Time) Result {
	var result Result
	data, err := io.ReadAll(io.LimitReader(body, maxBuffered+1))
	var parsed response
	if err != nil || len(data) > maxBuffered || json.Unmarshal(data, &parsed) != nil ||
		!parsed.valid() || len(parsed.Choices) != count {
		return fail(ctx, w, result, 502, "invalid_upstream_response")
	}
	seen := make(map[int]bool, count)
	for _, c := range parsed.Choices {
		if c.Index < 0 || c.Index >= count || seen[c.Index] || c.Finish == "" || c.Message == nil {
			return fail(ctx, w, result, 502, "invalid_upstream_response")
		}
		seen[c.Index] = true
		result.recordFinish(c.Finish)
	}
	result.recordUsage(parsed.Usage)
	result.FirstMS = elapsedMS(start)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	result.Status = 200
	if _, err := w.Write(data); err != nil {
		result.Reason = "client_disconnected"
		return result
	}
	result.Completed, result.Reason = true, "ok"
	return result
}

// A tool call's arguments can arrive in several SSE events. The tool becomes
// usable upon its choice's finish marker if the accumulated arguments are valid
// JSON and a function name was present.
type pendingTool struct {
	hasName bool
	args    strings.Builder
}

type choiceState struct {
	done  bool
	tools map[int]*pendingTool
}

func (s *choiceState) useful(msg *message, finish string) bool {
	if msg == nil {
		return s.finishedTool(finish)
	}
	for _, tool := range msg.ToolCalls {
		s.appendTool(tool.Index, tool.Function)
	}
	if msg.FunctionCall != nil {
		s.appendTool(-1, *msg.FunctionCall)
	}
	var content string
	return (json.Unmarshal(msg.Content, &content) == nil && content != "") ||
		msg.Refusal != "" || s.finishedTool(finish)
}

func (s *choiceState) appendTool(index int, f function) {
	if s.tools == nil {
		s.tools = make(map[int]*pendingTool)
	}
	t := s.tools[index]
	if t == nil {
		t = &pendingTool{}
		s.tools[index] = t
	}
	t.hasName = t.hasName || f.Name != ""
	t.args.WriteString(f.Arguments)
}

func (s *choiceState) finishedTool(finish string) bool {
	if finish != "tool_calls" && finish != "function_call" {
		return false
	}
	for _, t := range s.tools {
		if t.hasName && json.Valid([]byte(t.args.String())) {
			return true
		}
	}
	return false
}

func forwardStream(ctx context.Context, w http.ResponseWriter, body io.Reader, count int, start time.Time) Result {
	var result Result
	states := make([]choiceState, count)
	finished := 0
	scanner := bufio.NewScanner(io.LimitReader(body, maxStream+1))
	scanner.Buffer(make([]byte, 4096), maxEvent+1)
	scanner.Split(providermedia.SplitSSELine)
	var frame, data bytes.Buffer
	total := 0

	send := func(buf []byte) error {
		if result.Status == 0 {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(200)
			result.Status = 200
		}
		if _, err := w.Write(buf); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	}

	for scanner.Scan() {
		line := scanner.Bytes()
		total += len(line)
		if total > maxStream || frame.Len()+len(line) > maxEvent {
			return fail(ctx, w, result, 502, "upstream_stream_interrupted")
		}
		frame.Write(line)
		if !bytes.HasSuffix(line, []byte("\n")) && !bytes.HasSuffix(line, []byte("\r")) {
			continue
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) != 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			switch string(field) {
			case "data":
				data.Write(bytes.TrimPrefix(value, []byte(" ")))
				data.WriteByte('\n')
			case "", "event", "id", "retry": // SSE comments and metadata.
			default:
				return fail(ctx, w, result, 502, "upstream_stream_interrupted")
			}
			continue
		}
		if data.Len() == 0 {
			// Heartbeats are forwarded but never count as first useful output.
		} else if bytes.Equal(bytes.TrimSpace(data.Bytes()), []byte("[DONE]")) {
			if finished != count {
				return fail(ctx, w, result, 502, "upstream_stream_interrupted")
			}
			if err := send(frame.Bytes()); err != nil {
				return fail(ctx, w, result, 502, "client_disconnected")
			}
			result.Completed, result.Reason = true, "ok"
			return result
		} else if err := inspectChunk(data.Bytes(), states, &finished, &result, start); err != nil {
			return fail(ctx, w, result, 502, "upstream_stream_interrupted")
		}
		if err := send(frame.Bytes()); err != nil {
			return fail(ctx, w, result, 502, "client_disconnected")
		}
		frame.Reset()
		data.Reset()
	}
	// Even a finish marker plus usage is incomplete without an explicit DONE.
	return fail(ctx, w, result, 502, "upstream_stream_interrupted")
}

func inspectChunk(data []byte, states []choiceState, finished *int, result *Result, start time.Time) error {
	var parsed response
	if json.Unmarshal(data, &parsed) != nil || !parsed.valid() {
		return errInvalid
	}
	indices := make(map[int]bool, len(parsed.Choices))
	for _, c := range parsed.Choices {
		if c.Index < 0 || c.Index >= len(states) || indices[c.Index] || states[c.Index].done {
			return errInvalid
		}
		indices[c.Index] = true
		state := &states[c.Index]
		if c.Delta == nil && c.Finish == "" {
			return errInvalid
		}
		if !result.HasText && c.Delta != nil {
			var text string
			result.HasText = json.Unmarshal(c.Delta.Content, &text) == nil && strings.TrimSpace(text) != ""
		}
		if result.FirstMS == 0 && state.useful(c.Delta, c.Finish) {
			result.FirstMS = elapsedMS(start)
		}
		if c.Finish != "" {
			state.done = true
			(*finished)++
			result.recordFinish(c.Finish)
		}
	}
	result.recordUsage(parsed.Usage)
	return nil
}

func elapsedMS(start time.Time) float64 {
	return max(0.001, float64(time.Since(start).Nanoseconds())/1e6)
}

func fail(ctx context.Context, w http.ResponseWriter, r Result, status int, reason string) Result {
	// An interrupted upstream stream stays a single attempt with a terminal
	// error frame. Never append a synthetic DONE or forward provider errors.
	if ctx.Err() == context.DeadlineExceeded {
		status, reason = 504, "deadline_exceeded"
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	} else if ctx.Err() == context.Canceled || reason == "client_disconnected" {
		r.Reason = "client_disconnected"
		if r.Status == 0 {
			r.Status = 499
		}
		return r
	}
	r.Reason = reason
	var text string
	switch reason {
	case "invalid_request":
		text = "Invalid Chat Completions request."
	case "upstream_unreachable":
		text = "Could not connect to the selected model endpoint."
	case "upstream_http_error":
		text = "The selected model endpoint returned an error."
	case "deadline_exceeded":
		text = "The model request exceeded its time limit."
	case "upstream_stream_interrupted":
		text = "The model stream ended before its required terminal event."
	default:
		text = "The selected model endpoint returned an invalid response."
	}
	kind := "server_error"
	if reason == "invalid_request" {
		kind = "invalid_request_error"
	}
	payload, _ := json.Marshal(map[string]any{
		"error": map[string]string{"message": text, "type": kind, "code": reason},
	})
	if r.Status == 0 {
		r.Status = status
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(payload)
	} else {
		_, _ = w.Write(append(append([]byte("data: "), payload...), '\n', '\n'))
		_ = http.NewResponseController(w).Flush()
	}
	return r
}
