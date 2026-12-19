// Package messages relays the native Anthropic Messages and token-count APIs.
package messages

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/providermedia"
	"llmr.local/internal/relay"
	"llmr.local/internal/responses"
)

const (
	maxBuffered = 8 << 20
	maxEvent    = 1 << 20
	maxStream   = 32 << 20
)

type Result struct {
	relay.Result
	Calls []responses.Call
}

// Forward makes one upstream attempt. The caller owns admission policy and the
// upstream destination. Newly generated client-side tools must pass before
// before any part of their output is released.
func Forward(ctx context.Context, w http.ResponseWriter, body []byte, target relay.Target, headers http.Header, rawQuery string, count bool, before func(responses.Call) error) Result {
	start := time.Now()
	controller := http.NewResponseController(w)
	if deadline, ok := ctx.Deadline(); ok && controller.SetWriteDeadline(deadline) == nil {
		defer controller.SetWriteDeadline(time.Time{})
	}
	fields, ok := decodeObject(body)
	if !ok || !uniqueJSON(body) || target.Client == nil || target.Model == "" {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	var stream bool
	if raw, exists := fields["stream"]; exists {
		if isNull(raw) || json.Unmarshal(raw, &stream) != nil || count && stream {
			return fail(ctx, w, Result{}, 400, "invalid_request")
		}
	}
	fields["model"], _ = json.Marshal(target.Model)
	payload, err := json.Marshal(fields)
	if err != nil {
		return fail(ctx, w, Result{}, 400, "invalid_request")
	}
	endpoint := strings.TrimRight(target.BaseURL, "/") + "/messages"
	if count {
		endpoint += "/count_tokens"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fail(ctx, w, Result{}, 502, "upstream_unreachable")
	}
	req.URL.RawQuery = rawQuery
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	for _, name := range []string{"anthropic-version", "anthropic-beta"} {
		for _, value := range headers.Values(name) {
			req.Header.Add(name, value)
		}
	}
	if target.Key != "" {
		req.Header.Set("x-api-key", target.Key)
	}
	client := *target.Client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	upstream, err := client.Do(req)
	if err != nil {
		return fail(ctx, w, Result{}, 502, "upstream_unreachable")
	}
	defer func() { upstream.Body.Close() }()
	if upstream.StatusCode != 200 {
		status := upstream.StatusCode
		if status < 400 || status > 599 {
			status = 502
		}
		return fail(ctx, w, Result{}, status, "upstream_http_error")
	}
	state := tracker{start: start, before: before}
	if stream {
		if !providermedia.Prepare(upstream, providermedia.SSE) {
			return fail(ctx, w, state.result, 502, "invalid_upstream_response")
		}
		return forwardStream(ctx, w, upstream.Body, &state)
	}
	if !providermedia.Prepare(upstream, providermedia.JSON) {
		return fail(ctx, w, state.result, 502, "invalid_upstream_response")
	}
	return forwardBuffered(ctx, w, upstream.Body, &state, count)
}

func forwardBuffered(ctx context.Context, w http.ResponseWriter, body io.Reader, state *tracker, count bool) Result {
	data, err := io.ReadAll(io.LimitReader(body, maxBuffered+1))
	fields, ok := decodeObject(data)
	if err != nil || len(data) > maxBuffered || !ok || !uniqueJSON(data) || !isNull(fields["error"]) {
		return fail(ctx, w, state.result, 502, "invalid_upstream_response")
	}
	if count {
		n, ok := number(fields["input_tokens"])
		if !ok {
			return fail(ctx, w, state.result, 502, "invalid_upstream_response")
		}
		state.result.Input, state.result.UsageKnown = n, true
		state.result.FirstMS = elapsedMS(state.start)
		data, _ = json.Marshal(map[string]int{"input_tokens": n})
	} else if !state.buffered(fields) {
		return fail(ctx, w, state.result, 502, "invalid_upstream_response")
	}
	if ctx.Err() != nil {
		return fail(ctx, w, state.result, 502, "client_disconnected")
	}
	if !state.admit() {
		return fail(ctx, w, state.result, 409, "tool_call_blocked")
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
	var frame, data, held bytes.Buffer
	var eventName string
	total := 0
	send := func(data []byte) error {
		if state.result.Status == 0 {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(200)
			state.result.Status = 200
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	}
	interrupted := func() Result {
		return fail(ctx, w, state.result, 502, "upstream_stream_interrupted")
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		total += len(line)
		if total > maxStream || frame.Len()+len(line) > maxEvent {
			return interrupted()
		}
		frame.Write(line)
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
					return interrupted()
				}
				eventName = string(value)
			case "", "id", "retry": // SSE comments and transport metadata
			default:
				return interrupted()
			}
			continue
		}
		var terminal bool
		if data.Len() > 0 {
			var valid bool
			terminal, valid = state.event(data.Bytes(), eventName)
			if !valid {
				return interrupted()
			}
		} else if eventName != "" {
			return interrupted()
		}
		if ctx.Err() != nil {
			return fail(ctx, w, state.result, 502, "client_disconnected")
		}
		// Retain all frames from the first tool block until the complete
		// message is validated and every call has been admitted. Tool deltas
		// cannot escape in a truncated stream or before ledger admission.
		if len(state.pending) > 0 {
			held.Write(frame.Bytes())
			if terminal {
				if !state.admit() {
					return fail(ctx, w, state.result, 409, "tool_call_blocked")
				}
				if err := send(held.Bytes()); err != nil {
					return fail(ctx, w, state.result, 502, "client_disconnected")
				}
			}
		} else if err := send(frame.Bytes()); err != nil {
			return fail(ctx, w, state.result, 502, "client_disconnected")
		}
		if terminal {
			state.result.Completed, state.result.Reason = true, "ok"
			return state.result
		}
		frame.Reset()
		data.Reset()
		eventName = ""
	}
	return interrupted()
}

func elapsedMS(start time.Time) float64 {
	return max(0.001, float64(time.Since(start).Nanoseconds())/1e6)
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
	message := "The selected model endpoint returned an invalid Messages response."
	if reason == "invalid_request" {
		message = "Invalid Messages request."
	} else if reason == "upstream_unreachable" {
		message = "Could not connect to the selected model endpoint."
	} else if reason == "upstream_http_error" {
		message = "The selected model endpoint returned an error."
	} else if reason == "deadline_exceeded" {
		message = "The model request exceeded its time limit."
	} else if reason == "upstream_stream_interrupted" {
		message = "The model stream ended before completion or violated the Messages protocol."
	} else if reason == "tool_call_blocked" {
		message = "Tool call blocked. Review the agent session before continuing."
	}
	kind := "api_error"
	switch status {
	case 400, 409:
		kind = "invalid_request_error"
	case 401:
		kind = "authentication_error"
	case 403:
		kind = "permission_error"
	case 404:
		kind = "not_found_error"
	case 413:
		kind = "request_too_large"
	case 429:
		kind = "rate_limit_error"
	case 529:
		kind = "overloaded_error"
	}
	data, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": message}})
	if result.Status == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(data)
		result.Status = status
	} else {
		_, _ = w.Write(append(append([]byte("event: error\ndata: "), data...), '\n', '\n'))
		_ = http.NewResponseController(w).Flush()
	}
	return result
}
