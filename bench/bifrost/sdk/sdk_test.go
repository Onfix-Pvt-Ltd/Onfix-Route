package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/chat"
)

const request = `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}],"max_tokens":64,"stream":true,"stream_options":{"include_usage":true}}`

func TestLoopbackOnly(t *testing.T) {
	if got, err := loopbackOrigin("http://127.0.0.1:8080/v1"); err != nil || got != "http://127.0.0.1:8080" {
		t.Fatalf("valid base URL: %q, %v", got, err)
	}
	for _, raw := range []string{
		"https://api.openai.com/v1", "http://localhost:8080/v1",
		"http://127.0.0.1:8080/v1?target=example.com",
		"http://127.0.0.1:8080/v1#fragment", "http://127.0.0.1:8080/other",
		"http://test@127.0.0.1:8080/v1",
	} {
		if _, err := loopbackOrigin(raw); err == nil {
			t.Errorf("accepted disallowed origin %q", raw)
		}
	}
}

func TestRejectUnsupportedRequest(t *testing.T) {
	for _, suffix := range []string{
		`,"fallbacks":["other/model"]`, `,"max_completion_tokens":64`,
		`,"n":2`, `,"parallel_tool_calls":true`, `,"stream_options":{"include_usage":false}`,
	} {
		if _, err := decodeRequest([]byte(strings.TrimSuffix(request, "}") + suffix + "}")); err == nil {
			t.Errorf("accepted unsupported field %q", suffix)
		}
	}
	if _, err := decodeRequest([]byte(strings.Replace(request, `"max_tokens":64`, `"max_tokens":4`, 1))); err == nil {
		t.Error("accepted a limit Bifrost would raise")
	}
	if _, err := decodeRequest([]byte(strings.Replace(request, `"content":"hello"`, `"content":[{"type":"image_url","image_url":{"url":"https://example.invalid/photo"}}]`, 1))); err == nil {
		t.Error("accepted non-text message")
	}
}

func frame(w http.ResponseWriter, payload string) {
	fmt.Fprintf(w, "data: %s\n\n", payload)
	w.(http.Flusher).Flush()
}

func successfulStream(w http.ResponseWriter, middle, finish string) {
	w.Header().Set("Content-Type", "text/event-stream")
	frame(w, `{"id":"test","object":"chat.completion.chunk","created":123,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`)
	frame(w, middle)
	frame(w, fmt.Sprintf(`{"id":"test","object":"chat.completion.chunk","created":123,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":%q}]}`, finish))
	frame(w, `{"id":"test","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`)
	frame(w, "[DONE]")
}

func newTestTransport(t *testing.T, handler http.HandlerFunc) chat.Transport {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	tr, err := New(server.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}

func TestTextAndToolContracts(t *testing.T) {
	for _, tc := range []struct {
		name, extra, answer, finish string
	}{
		{
			name:   "schema",
			extra:  `,"response_format":{"type":"json_schema","json_schema":{"name":"answer","strict":true,"schema":{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}}}`,
			answer: `{"id":"test","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":"{\"answer\":\"ok\"}"},"finish_reason":null}]}`,
			finish: "stop",
		},
		{
			name:   "tool",
			extra:  `,"tools":[{"type":"function","function":{"name":"lookup","description":"Lookup item","strict":true,"parameters":{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}}}],"tool_choice":"required","parallel_tool_calls":false`,
			answer: `{"id":"test","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"lookup","arguments":"{\"id\":1}"}}]},"finish_reason":null}]}`,
			finish: "tool_calls",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			wireRequest := make(chan map[string]any, 1)
			tr := newTestTransport(t, func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
					t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
				}
				var got map[string]any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				select {
				case wireRequest <- got:
				default:
				}
				successfulStream(w, tc.answer, tc.finish)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var gotText, toolID, toolName, args, finish string
			var input, output, done int
			err := tr.Stream(ctx, []byte(strings.TrimSuffix(request, "}")+tc.extra+"}"), func(e chat.Event) error {
				gotText += e.Text
				toolID += e.ToolID
				toolName += e.ToolName
				args += e.ToolArgs
				if e.Finish != "" {
					finish = e.Finish
				}
				if e.Input > 0 || e.Output > 0 {
					input, output = e.Input, e.Output
				}
				if e.Done {
					done++
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if attempts.Load() != 1 || finish != tc.finish || input != 7 || output != 3 || done != 1 {
				t.Fatalf("attempts=%d finish=%q usage=(%d,%d) done=%d", attempts.Load(), finish, input, output, done)
			}
			if tc.name == "schema" && gotText != `{"answer":"ok"}` {
				t.Errorf("unexpected response text %q", gotText)
			}
			if tc.name == "tool" && (toolID != "call-1" || toolName != "lookup" || args != `{"id":1}`) {
				t.Errorf("tool delta mismatch: %q %q %q", toolID, toolName, args)
			}
			got := <-wireRequest
			if got["model"] != "gpt-4o-mini" || got["stream"] != true || (got["max_completion_tokens"] != float64(64) && got["max_tokens"] != float64(64)) {
				t.Errorf("model, streaming or budget altered: %+v", got)
			}
			options, _ := got["stream_options"].(map[string]any)
			if options["include_usage"] != true {
				t.Error("upstream usage missing")
			}
			var expected map[string]any
			if err := json.Unmarshal([]byte("{"+strings.TrimPrefix(tc.extra, ",")+"}"), &expected); err != nil {
				t.Fatal(err)
			}
			// Direct comparison of the exact schema and tool definition values
			// detects any rewriting by Bifrost's typed adapters.
			for key, want := range expected {
				wantJSON, _ := json.Marshal(want)
				gotJSON, _ := json.Marshal(got[key])
				if string(wantJSON) != string(gotJSON) {
					t.Errorf("%s: want %s got %s", key, wantJSON, gotJSON)
				}
			}
		})
	}
}

func TestFailureAndCancellation(t *testing.T) {
	t.Run("provider outage", func(t *testing.T) {
		var attempts atomic.Int32
		tr := newTestTransport(t, func(w http.ResponseWriter, _ *http.Request) {
			attempts.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"message":"outage","type":"server_error"}}`)
		})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := tr.Stream(ctx, []byte(request), func(e chat.Event) error {
			if e.Done {
				t.Error("outage produced terminal success")
			}
			return nil
		})
		if err == nil || attempts.Load() != 1 {
			t.Fatalf("err=%v attempts=%d", err, attempts.Load())
		}
	})
	t.Run("truncated stream", func(t *testing.T) {
		tr := newTestTransport(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			frame(w, `{"id":"test","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":null}]}`)
		})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := tr.Stream(ctx, []byte(request), func(e chat.Event) error {
			if e.Done {
				t.Error("truncation produced terminal success")
			}
			return nil
		})
		if err == nil {
			t.Fatal("truncation produced no error")
		}
	})
	t.Run("caller cancellation", func(t *testing.T) {
		release := make(chan struct{})
		tr := newTestTransport(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			frame(w, `{"id":"test","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":null}]}`)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		defer close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := tr.Stream(ctx, []byte(request), func(e chat.Event) error {
			if e.Text == "partial" {
				cancel()
			}
			if e.Done {
				t.Error("cancellation produced terminal success")
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want caller cancellation, got %v", err)
		}
	})
}
