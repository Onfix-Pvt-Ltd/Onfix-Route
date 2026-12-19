package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const token = "upstream-key-for-tests"

const streamRequest = `{"model":"auto","messages":[{"role":"user","content":"Give the value"}],"stream":true,"stream_options":{"include_usage":true},"tool_choice":"required","tools":[{"type":"function","function":{"name":"get_value","parameters":{"type":"object","properties":{}},"strict":true}}]}`

func upstream(t *testing.T, handler http.HandlerFunc) Target {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return Target{BaseURL: server.URL + "/v1", Model: "actual-model", Key: token, Client: client}
}

func invoke(t *testing.T, target Target, request string) (*httptest.ResponseRecorder, Result) {
	t.Helper()
	w := httptest.NewRecorder()
	w.Header().Set("X-LLMR-Decision-ID", "decision-test")
	result := Forward(t.Context(), w, []byte(request), target)
	if w.Header().Get("X-LLMR-Decision-ID") != "decision-test" {
		t.Fatal("lost the caller's receipt header")
	}
	return w, result
}

func assertRequest(t *testing.T, r *http.Request, original string) {
	t.Helper()
	if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" ||
		r.Header.Get("Authorization") != "Bearer "+token {
		t.Error("upstream path or credential is incorrect")
	}
	var got, want map[string]any
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Error(err)
		return
	}
	if err := json.Unmarshal([]byte(original), &want); err != nil {
		t.Error(err)
		return
	}
	want["model"] = "actual-model"
	if !reflect.DeepEqual(got, want) {
		t.Error("forwarded request lost or rewrote fields", got, want)
	}
}

func TestBufferedPreservesFields(t *testing.T) {
	request := `{"model":"auto","messages":[{"role":"user","content":"Return value"}],"response_format":{"type":"json_schema","json_schema":{"name":"answer","strict":true,"schema":{"type":"object","properties":{"answer":{"type":"integer"}},"required":["answer"]}}},"max_tokens":64}`
	const body = `{"id":"chatcmpl-1","model":"actual-model","choices":[{"index":0,"message":{"role":"assistant","content":"{\"answer\":7}"},"finish_reason":"stop","logprobs":null}],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12,"prompt_tokens_details":{"cached_tokens":0}}}`
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequest(t, r, request)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "provider-secret="+token)
		io.WriteString(w, body)
	})
	w, result := invoke(t, target, request)
	if w.Code != 200 || w.Body.String() != body || result != (Result{Status: 200, Input: 9, Output: 3, UsageKnown: true, Completed: true, Reason: "ok", Finish: "stop", FirstMS: result.FirstMS}) ||
		result.FirstMS <= 0 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("unexpected buffered result %+v body %s", result, w.Body.String())
	}
}

func TestStreamPreservesToolDeltas(t *testing.T) {
	lines := []string{
		": keepalive\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":null},\"finish_reason\":null}]}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_a\",\"type\":\"function\",\"function\":{\"name\":\"get_value\",\"arguments\":\"{\"}}]},\"finish_reason\":null}]}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"}\"}}]},\"finish_reason\":null}]}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n",
		"data: {\"choices\":[],\ndata: \"usage\":{\"prompt_tokens\":7,\"completion_tokens\":4}}\n\n",
		"data: [DONE]\n\n",
	}
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequest(t, r, streamRequest)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		for i, line := range lines {
			if i == 4 {
				time.Sleep(35 * time.Millisecond)
			}
			io.WriteString(w, line)
			w.(http.Flusher).Flush()
		}
	})
	w, result := invoke(t, target, streamRequest)
	if !result.Completed || result.Finish != "tool_calls" || !result.UsageKnown || result.Input != 7 ||
		result.Output != 4 || result.FirstMS < 30 || w.Body.String() != strings.Join(lines, "") || !w.Flushed {
		t.Fatalf("unexpected SSE result %+v body %s", result, w.Body.String())
	}
}

func TestStreamIncompleteAndRedacted(t *testing.T) {
	const marker = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"},\"finish_reason\":null}]}\n\n"
	const finish = "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
	const usage = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":4}}\n\n"
	for name, tail := range map[string]string{
		"cut_mid_answer":     "",
		"cut_after_finish":   finish,
		"cut_after_usage":    finish + usage,
		"done_before_finish": "data: [DONE]\n\n",
		"provider_error":     "data: {\"error\":{\"message\":\"" + token + "\"}}\n\n",
		"malformed":          "data: nope\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, marker+tail)
			})
			w, result := invoke(t, target, streamRequest)
			body := w.Body.String()
			if result.Completed || result.Status != 200 || result.Reason != "upstream_stream_interrupted" || calls.Load() != 1 ||
				strings.Contains(body, "[DONE]") || strings.Contains(body, token) || !strings.Contains(body, `"error":`) {
				t.Fatalf("unexpected failure %+v body %s", result, body)
			}
		})
	}
}

func TestMissingAndZeroUsage(t *testing.T) {
	for _, withUsage := range []bool{false, true} {
		target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			if withUsage {
				io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\n")
			}
			io.WriteString(w, "data: [DONE]\n\n")
		})
		_, result := invoke(t, target, streamRequest)
		if !result.Completed || result.UsageKnown != withUsage || result.Input != 0 || result.Output != 0 || result.FirstMS != 0 {
			t.Fatal(result)
		}
	}
}

func TestSanitizeUpstreamHTTPFailure(t *testing.T) {
	var attempts atomic.Int32
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(503)
		fmt.Fprint(w, token)
	})
	w, result := invoke(t, target, streamRequest)
	if result.Status != 503 || result.Reason != "upstream_http_error" || result.Completed || attempts.Load() != 1 ||
		w.Code != 503 || strings.Contains(w.Body.String(), token) || !strings.Contains(w.Body.String(), `"error":`) {
		t.Fatal(result, w.Body.String())
	}
}

func TestInvalidResponseBeforeStream(t *testing.T) {
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"error":{"message":"`+token+`"}}`)
	})
	for _, request := range []string{streamRequest, `{"model":"auto","messages":[]}`} {
		w, result := invoke(t, target, request)
		if w.Code != 502 || result.Completed || strings.Contains(w.Body.String(), token) {
			t.Fatal(result, w.Body.String())
		}
	}
}

func TestProviderMediaCompatibility(t *testing.T) {
	const buffered = `{"choices":[{"index":0,"message":{"content":"hello"},"finish_reason":"stop"}]}`
	const chunk = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\r\n\r\n"
	const stream = chunk + "data: [DONE]\r\n\r\n"
	for _, tc := range []struct {
		name, body string
		headers    []string
		stream, ok bool
	}{
		{"missing-stream", "\xef\xbb\xbf\r\n" + stream, nil, true, true},
		{"plain-stream", stream, []string{"text/plain"}, true, true},
		{"malformed-stream", stream, []string{"text/event-stream; charset="}, true, true},
		{"duplicate-stream", stream, []string{"text/event-stream", "text/event-stream"}, true, true},
		{"conflicting-stream", stream, []string{"text/event-stream", "application/json"}, true, false},
		{"wrong-stream", buffered, []string{"text/plain"}, true, false},
		{"truncated-stream", chunk, nil, true, false},
		{"missing-json", "\xef\xbb\xbf\r\n" + buffered, nil, false, true},
		{"plain-json", buffered, []string{"text/plain"}, false, true},
		{"malformed-json", buffered, []string{"application/json; charset="}, false, true},
		{"conflicting-json", buffered, []string{"text/html"}, false, false},
		{"wrong-json", stream, []string{"text/plain"}, false, false},
		{"invalid-json", `{"error":{"message":"` + token + `"}}`, nil, false, false},
		{"html", "<html>" + token + "</html>\n\n", []string{"text/event-stream"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header()["Content-Type"] = tc.headers // nil suppresses net/http sniffing.
				_, _ = io.WriteString(w, tc.body)
			})
			w, result := invoke(t, target, fmt.Sprintf(`{"stream":%t}`, tc.stream))
			if result.Completed != tc.ok || attempts.Load() != 1 || strings.Contains(w.Body.String(), token) {
				t.Fatalf("unexpected result %+v, body %s", result, w.Body.String())
			}
			if tc.ok && w.Body.String() != strings.TrimPrefix(tc.body, "\xef\xbb\xbf") {
				t.Fatal("response framing was altered")
			}
		})
	}
}

func TestDeadline(t *testing.T) {
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	result := Forward(ctx, w, []byte(streamRequest), target)
	if result.Status != 504 || result.Completed || result.Reason != "deadline_exceeded" || w.Code != 504 {
		t.Fatal(result, w.Body.String())
	}
}

func TestMultipleChoicesRequireIndependentFinishes(t *testing.T) {
	request := `{"model":"auto","stream":true,"n":2,"messages":[{"role":"user","content":"two answers"}]}`
	for _, all := range []bool{false, true} {
		target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"first\"},\"finish_reason\":\"stop\"}]}\n\n")
			if all {
				io.WriteString(w, "data: {\"choices\":[{\"index\":1,\"delta\":{\"content\":\"second\"},\"finish_reason\":\"length\"}]}\n\n")
			}
			io.WriteString(w, "data: [DONE]\n\n")
		})
		w, result := invoke(t, target, request)
		if result.Completed != all || strings.Contains(w.Body.String(), "[DONE]") != all || (all && result.Finish != "multiple") {
			t.Fatal(result, w.Body.String())
		}
	}
}

func TestCancelClosesUpstream(t *testing.T) {
	upstreamCanceled := make(chan struct{})
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"first\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(upstreamCanceled)
		case <-time.After(3 * time.Second):
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resultCh := make(chan Result, 1)
	w := &cancelWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	go func() { resultCh <- Forward(ctx, w, []byte(streamRequest), target) }()
	select {
	case result := <-resultCh:
		if result.Completed || result.Status != 200 || result.Reason != "client_disconnected" {
			t.Error(result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not exit after cancellation")
	}
	select {
	case <-upstreamCanceled:
	case <-time.After(time.Second):
		t.Fatal("upstream did not observe cancellation")
	}
}

type cancelWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelWriter) Flush() {
	w.ResponseRecorder.Flush()
	w.cancel()
}
