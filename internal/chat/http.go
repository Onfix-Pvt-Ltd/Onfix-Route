package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// HTTP is a single-attempt Chat Completions client. A redirect must never move
// a request (including credentials) to a destination the caller didn't select.
type HTTP struct {
	endpoint, key string
	session       string
	client        *http.Client
}

func NewHTTP(base, key string) (*HTTP, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(base, "#") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return nil, errors.New("base URL must be HTTPS or loopback HTTP without credentials, query or fragment")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 32
	return &HTTP{endpoint: strings.TrimRight(base, "/") + "/chat/completions", key: key, client: &http.Client{
		Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// WithSession scopes a sequence of tool turns without changing other calls
// on the pooled client. An LLMR endpoint binds this ID to one deployment.
func (h *HTTP) WithSession(id string) *HTTP {
	scoped := *h
	scoped.session = id
	return &scoped
}

func (h *HTTP) Close() { h.client.CloseIdleConnections() }

type HTTPError int

func (e HTTPError) Error() string { return fmt.Sprintf("upstream HTTP %d", int(e)) }

func (h *HTTP) Stream(ctx context.Context, body []byte, emit func(Event) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid request")
	}
	if h.key != "" {
		req.Header.Set("Authorization", "Bearer "+h.key)
	}
	req.Header.Set("Content-Type", "application/json")
	if h.session != "" {
		req.Header.Set("X-LLMR-Session", h.session)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("upstream connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return HTTPError(resp.StatusCode)
	}
	return decode(io.LimitReader(resp.Body, 4<<20), emit)
}

type chunk struct {
	Choices []struct {
		Index  int
		Finish string `json:"finish_reason"`
		Delta  struct {
			Content string
			Legacy  *json.RawMessage `json:"function_call"`
			Tools   []struct {
				Index    int
				ID       string
				Type     string
				Function struct{ Name, Arguments string }
			} `json:"tool_calls"`
		}
	}
	Usage *struct {
		Input  *int `json:"prompt_tokens"`
		Output *int `json:"completion_tokens"`
	}
	Error *json.RawMessage
}

var ErrRepeatedUsage = errors.New("expected one final usage record")

// The experiment requires one choice and at most one function call. Reject
// unsupported deltas rather than merging multiple choices into one answer.
func decode(r io.Reader, emit func(Event) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var data []byte
	finished, billed := false, false
	for scanner.Scan() {
		line := scanner.Bytes()
		if bytes.HasPrefix(line, []byte("data:")) {
			data = append(data, bytes.TrimPrefix(line[5:], []byte(" "))...)
			data = append(data, '\n')
			continue
		}
		if len(line) > 0 || len(data) == 0 {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]")) {
			if !finished {
				return io.ErrUnexpectedEOF
			}
			return emit(Event{Done: true})
		}
		var c chunk
		if err := json.Unmarshal(data, &c); err != nil || c.Error != nil || len(c.Choices) > 1 {
			return errors.New("invalid or failed stream")
		}
		data = data[:0]
		var e Event
		if u := c.Usage; u != nil && (u.Input != nil || u.Output != nil) {
			if billed {
				return ErrRepeatedUsage
			}
			billed = true
			e.UsageKnown = u.Input != nil && u.Output != nil
			if u.Input != nil {
				e.Input = *u.Input
			}
			if u.Output != nil {
				e.Output = *u.Output
			}
		}
		if len(c.Choices) == 1 {
			part := c.Choices[0]
			if finished || part.Index != 0 || len(part.Delta.Tools) > 1 || part.Delta.Legacy != nil {
				return errors.New("unexpected stream choice")
			}
			e.Text, e.Finish = part.Delta.Content, part.Finish
			if len(part.Delta.Tools) > 0 {
				call := part.Delta.Tools[0]
				e.HasTool = true
				if call.Index != 0 || call.Type != "" && call.Type != "function" {
					return errors.New("unexpected function index")
				}
				e.ToolID, e.ToolName, e.ToolArgs = call.ID, call.Function.Name, call.Function.Arguments
			}
			finished = e.Finish != ""
		}
		if err := emit(e); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
