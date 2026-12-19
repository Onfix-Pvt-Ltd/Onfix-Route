// Package responses forwards the native, stateless Responses API.
package responses

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/providermedia"
	"llmr.local/internal/relay"
)

const (
	maxBuffered = 8 << 20
	maxEvent    = 1 << 20
	maxStream   = 32 << 20
	maxItems    = 4096
)

// Call identifies a client-side tool call. Name includes the optional
// function namespace, separated by a dot. Arguments are deliberately omitted.
type Call struct {
	ID, Type, Name string
}

// Result records only delivery metadata and successfully admitted call IDs.
type Result struct {
	relay.Result
	Calls      []Call
	ResponseID string
	// FailureCode is an allowlisted provider classification. It never contains
	// upstream messages, arbitrary codes, or the contents of a failed event.
	FailureCode string
}

var (
	errInvalid    = errors.New("invalid Responses event")
	errBlocked    = errors.New("tool call not admitted")
	errFailed     = errors.New("upstream response failed")
	errIncomplete = errors.New("upstream response incomplete")
)

// Forward performs one native Responses request. The caller supplies the
// selected upstream and owns policy, session association, and reservations.
// Each new call must pass before before any SSE event or JSON body exposes it.
func Forward(ctx context.Context, w http.ResponseWriter, body []byte, target relay.Target, before func(Call) error) Result {
	start := time.Now()
	if deadline, ok := ctx.Deadline(); ok {
		controller := http.NewResponseController(w)
		if controller.SetWriteDeadline(deadline) == nil {
			defer controller.SetWriteDeadline(time.Time{})
		}
	}
	var fields map[string]json.RawMessage
	var stream bool
	if !uniqueJSON(body, false) || json.Unmarshal(body, &fields) != nil || fields == nil || target.Client == nil || target.Model == "" {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	if raw := fields["stream"]; raw != nil {
		if json.Unmarshal(raw, &stream) != nil {
			return fail(ctx, w, Result{}, 400, "invalid_request")
		}
	}
	fields["model"], _ = json.Marshal(target.Model)
	payload, err := json.Marshal(fields)
	if err != nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(target.BaseURL, "/")+"/responses", bytes.NewReader(payload))
	if err != nil {
		return fail(ctx, w, Result{}, 502, "upstream_unreachable")
	}
	// Disable transport replay and redirect handling. Keep the selected
	// client's connection pool and timeout configuration.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if target.Key != "" {
		req.Header.Set("Authorization", "Bearer "+target.Key)
	}
	client := *target.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Jar = nil
	upstream, err := client.Do(req)
	if err != nil {
		return fail(ctx, w, Result{}, 502, "upstream_unreachable")
	}
	defer func() { upstream.Body.Close() }()
	if upstream.StatusCode != http.StatusOK {
		status := upstream.StatusCode
		if status < 400 || status > 599 {
			status = 502
		}
		return fail(ctx, w, Result{}, status, "upstream_http_error")
	}
	state := newTracker(before, start)
	if stream {
		if !providermedia.Prepare(upstream, providermedia.SSE) {
			return fail(ctx, w, state.result, 502, "invalid_upstream_response")
		}
		return forwardStream(ctx, w, upstream.Body, state)
	}
	if !providermedia.Prepare(upstream, providermedia.JSON) {
		return fail(ctx, w, state.result, 502, "invalid_upstream_response")
	}
	return forwardBuffered(ctx, w, upstream.Body, state)
}

func forwardBuffered(ctx context.Context, w http.ResponseWriter, body io.Reader, state *tracker) Result {
	data, err := io.ReadAll(io.LimitReader(body, maxBuffered+1))
	var response wireResponse
	if err != nil || len(data) > maxBuffered || !uniqueJSON(data, true) || json.Unmarshal(data, &response) != nil {
		return fail(ctx, w, state.result, 502, "invalid_upstream_response")
	}
	if err := state.terminal(response); err != nil {
		return eventFailure(ctx, w, state.result, err, false)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	state.result.Status = 200
	if _, err := w.Write(data); err != nil {
		return fail(ctx, w, state.result, 502, "client_disconnected")
	}
	state.result.Completed, state.result.Reason = true, "ok"
	return state.result
}

func forwardStream(ctx context.Context, w http.ResponseWriter, body io.Reader, state *tracker) Result {
	scanner := bufio.NewScanner(io.LimitReader(body, maxStream+1))
	scanner.Buffer(make([]byte, 4096), maxEvent+1)
	scanner.Split(providermedia.SplitSSELine)
	var frame, data bytes.Buffer
	var eventName string
	total := 0
	send := func() error {
		if state.result.Status == 0 {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(200)
			state.result.Status = 200
		}
		if _, err := w.Write(frame.Bytes()); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		total += len(line)
		if total > maxStream || frame.Len()+len(line) > maxEvent {
			return fail(ctx, w, state.result, 502, "upstream_stream_interrupted")
		}
		frame.Write(line)
		// An unterminated frame cannot establish protocol completion.
		if !bytes.HasSuffix(line, []byte("\n")) && !bytes.HasSuffix(line, []byte("\r")) {
			continue
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) != 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "data":
				data.Write(value)
				data.WriteByte('\n')
			case "event":
				if eventName != "" || len(value) == 0 {
					return fail(ctx, w, state.result, 502, "upstream_stream_interrupted")
				}
				eventName = string(value)
			case "", "id", "retry": // SSE comments and metadata.
			default:
				return fail(ctx, w, state.result, 502, "upstream_stream_interrupted")
			}
			continue
		}
		var terminal bool
		if data.Len() > 0 {
			var err error
			terminal, err = state.inspectEvent(data.Bytes(), eventName)
			if err != nil {
				if errors.Is(err, errFailed) || errors.Is(err, errIncomplete) {
					state.result.FailureCode = FailureCode(data.Bytes())
				}
				return eventFailure(ctx, w, state.result, err, true)
			}
		}
		if err := ctx.Err(); err != nil {
			return fail(ctx, w, state.result, 502, "client_disconnected")
		}
		if err := send(); err != nil {
			return fail(ctx, w, state.result, 502, "client_disconnected")
		}
		if terminal {
			// response.completed is the required terminal marker. Responses
			// providers need not send the Chat Completions [DONE] sentinel.
			state.result.Completed, state.result.Reason = true, "ok"
			return state.result
		}
		data.Reset()
		frame.Reset()
		eventName = ""
	}
	return fail(ctx, w, state.result, 502, "upstream_stream_interrupted")
}

func eventFailure(ctx context.Context, w http.ResponseWriter, result Result, err error, stream bool) Result {
	switch {
	case errors.Is(err, errBlocked):
		return fail(ctx, w, result, 409, "tool_call_blocked")
	case errors.Is(err, errFailed):
		return fail(ctx, w, result, 502, "upstream_response_failed")
	case errors.Is(err, errIncomplete):
		return fail(ctx, w, result, 502, "upstream_response_incomplete")
	case stream:
		return fail(ctx, w, result, 502, "upstream_stream_interrupted")
	default:
		return fail(ctx, w, result, 502, "invalid_upstream_response")
	}
}

func fail(ctx context.Context, w http.ResponseWriter, result Result, status int, reason string) Result {
	if ctx.Err() == context.DeadlineExceeded {
		status, reason = 504, "deadline_exceeded"
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	} else if ctx.Err() == context.Canceled || reason == "client_disconnected" {
		result.Reason = "client_disconnected"
		if result.Status == 0 {
			result.Status = 499
		}
		return result
	}
	result.Reason = reason
	message := "The selected endpoint returned an invalid Responses event."
	switch reason {
	case "invalid_request":
		message = "Invalid Responses request."
	case "upstream_unreachable":
		message = "Could not connect to the selected model endpoint."
	case "upstream_http_error":
		message = "The selected model endpoint returned an error."
	case "deadline_exceeded":
		message = "The model request exceeded its time limit."
	case "upstream_stream_interrupted":
		message = "The model stream ended before its required terminal event or violated the Responses protocol."
	case "upstream_response_failed":
		message = "The selected model endpoint returned a failed response."
	case "upstream_response_incomplete":
		message = "The model response was incomplete."
	case "tool_call_blocked":
		message = "Tool call blocked. Review the agent session before continuing."
	}
	if result.Status == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		data, _ := json.Marshal(map[string]any{"error": map[string]any{
			"message": message, "type": "gateway_error", "code": reason, "param": nil,
		}})
		_, _ = w.Write(data)
		result.Status = status
	} else {
		// The HTTP status is already committed. A Responses error event
		// terminates the stream without forwarding provider-controlled errors.
		data, _ := json.Marshal(map[string]any{
			"type": "error", "code": reason, "message": message, "param": nil,
		})
		_, _ = w.Write(append(append([]byte("event: error\ndata: "), data...), '\n', '\n'))
		_ = http.NewResponseController(w).Flush()
	}
	return result
}
