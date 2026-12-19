package responses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/relay"
)

const secretKey = "upstream-secret"
const request = `{"model":"auto","input":[{"type":"function_call_output","call_id":"prior","output":"private input"}],"stream":true,"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"A":{"type":"string"},"a":{"type":"string"}}}}],"store":false}`
const funcItem = `{"id":"fc_1","type":"function_call","namespace":"repo","name":"lookup","call_id":"call_1","arguments":"{}","status":"completed"}`
const customItem = `{"id":"ct_1","type":"custom_tool_call","name":"apply_patch","call_id":"call_2","input":"fixed patch","status":"completed"}`

func sse(typ, payload string) string {
	return fmt.Sprintf("event: %s\r\ndata: {\"type\":%q,%s}\r\n\r\n", typ, typ, payload)
}

func itemEvent(phase string, index int, item string) string {
	return sse("response.output_item."+phase, fmt.Sprintf(`"output_index":%d,"item":%s`, index, item))
}

func terminal(status, items string) string {
	return sse("response."+status, fmt.Sprintf(`"response":{"id":"resp_test","status":%q,"output":[%s],"usage":{"input_tokens":9,"output_tokens":2}}`, status, items))
}

func provider(t *testing.T, handler http.HandlerFunc) relay.Target {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return relay.Target{BaseURL: server.URL + "/v1", Model: "actual", Key: secretKey, Client: server.Client()}
}

func stream(t *testing.T, value string) relay.Target {
	t.Helper()
	return provider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Set-Cookie", "provider-secret="+secretKey)
		_, _ = io.WriteString(w, value)
	})
}

func recorder() *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	w.Header().Set("X-LLMR-Decision-ID", "receipt")
	return w
}

func callCheck(t *testing.T, expected []Call, got []Call) {
	t.Helper()
	if !reflect.DeepEqual(expected, got) {
		t.Fatalf("calls: want %+v got %+v", expected, got)
	}
}

func TestBoundToolFramesAndNativeParameters(t *testing.T) {
	added := strings.ReplaceAll(funcItem, `"arguments":"{}"`, `"arguments":""`)
	added = strings.ReplaceAll(added, `"completed"`, `"in_progress"`)
	textItem := `{"type":"message","role":"assistant","id":"msg_1","content":[{"type":"output_text","text":"done"}]}`
	payload := ": heartbeat\r\n\r\n" +
		sse("response.created", `"response":{"id":"resp_test","status":"in_progress","output":[]}`) +
		itemEvent("added", 0, added) +
		sse("response.function_call_arguments.delta", `"item_id":"fc_1","output_index":0,"delta":"{"`) +
		sse("response.function_call_arguments.delta", `"item_id":"fc_1","output_index":0,"delta":"}"`) +
		sse("response.function_call_arguments.done", `"item_id":"fc_1","output_index":0,"arguments":"{}"`) +
		itemEvent("done", 0, funcItem) +
		itemEvent("done", 1, customItem) +
		itemEvent("done", 2, textItem) +
		terminal("completed", funcItem+","+customItem+","+textItem)
	target := provider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+secretKey ||
			r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("X-LLMR-Decision-ID") != "" {
			t.Error("unexpected upstream request")
		}
		var got, want map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_ = json.Unmarshal([]byte(request), &want)
		want["model"] = "actual"
		if !reflect.DeepEqual(got, want) {
			t.Error("native fields changed")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Set-Cookie", "private_header")
		_, _ = io.WriteString(w, payload)
	})
	w := recorder()
	var callbacks []Call
	r := Forward(t.Context(), w, []byte(request), target, func(c Call) error {
		if strings.Contains(w.Body.String(), c.ID) {
			t.Errorf("%s was already exposed", c.ID)
		}
		callbacks = append(callbacks, c)
		return nil
	})
	expected := []Call{{"call_1", "function_call", "repo.lookup"}, {"call_2", "custom_tool_call", "apply_patch"}}
	callCheck(t, expected, callbacks)
	callCheck(t, expected, r.Calls)
	if !r.Completed || r.Status != 200 || r.Reason != "ok" || r.ResponseID != "resp_test" || r.Finish != "tool_calls" ||
		!r.UsageKnown || r.Input != 9 || r.Output != 2 || !r.HasText || r.FirstMS <= 0 {
		t.Fatalf("result: %+v", r)
	}
	if w.Body.String() != payload || w.Header().Get("Set-Cookie") != "" || w.Header().Get("X-LLMR-Decision-ID") != "receipt" {
		t.Fatal("stream altered or response headers lost")
	}
}

func TestBufferedNativeResponse(t *testing.T) {
	const value = `{"id":"resp_buffered","object":"response","status":"completed","output":[` + customItem + `],"usage":{"input_tokens":0,"output_tokens":0,"input_tokens_details":{"cached_tokens":0}}}`
	target := provider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, value)
	})
	w := recorder()
	r := Forward(t.Context(), w, []byte(`{"model":"auto","input":"edit","stream":false}`), target, func(c Call) error {
		if w.Body.Len() != 0 {
			t.Fatal("buffered body exposed before admission")
		}
		return nil
	})
	if !r.Completed || !r.UsageKnown || r.FirstMS <= 0 || r.Finish != "tool_calls" || r.ResponseID != "resp_buffered" || w.Body.String() != value {
		t.Fatalf("unexpected result %+v", r)
	}
	callCheck(t, []Call{{"call_2", "custom_tool_call", "apply_patch"}}, r.Calls)
	w = recorder()
	r = Forward(t.Context(), w, []byte(`{"input":"edit"}`), target, func(Call) error { return errors.New(secretKey) })
	if r.Completed || r.Status != 409 || r.Reason != "tool_call_blocked" || len(r.Calls) != 0 || strings.Contains(w.Body.String(), "call_2") ||
		strings.Contains(w.Body.String(), secretKey) {
		t.Fatalf("admission failure leaked response: %+v %s", r, w.Body.String())
	}
}

func TestProviderMediaCompatibility(t *testing.T) {
	const buffered = `{"id":"resp_buffered","object":"response","status":"completed","output":[` + customItem + `]}`
	complete := itemEvent("done", 0, customItem) + terminal("completed", customItem)
	for _, tc := range []struct {
		name, body          string
		headers             []string
		stream, ok, blocked bool
	}{
		{"missing-stream", "\xef\xbb\xbf\r\n" + complete, nil, true, true, false},
		{"plain-stream", complete, []string{"text/plain"}, true, true, false},
		{"malformed-stream", complete, []string{"text/event-stream; charset="}, true, true, false},
		{"conflicting-stream", complete, []string{"application/json"}, true, false, false},
		{"truncated-stream", itemEvent("done", 0, customItem), nil, true, false, false},
		{"wrong-stream", buffered, nil, true, false, false},
		{"blocked-stream", complete, []string{"text/plain"}, true, false, true},
		{"missing-json", "\xef\xbb\xbf\r\n" + buffered, nil, false, true, false},
		{"plain-json", buffered, []string{"text/plain"}, false, true, false},
		{"malformed-json", buffered, []string{"application/json; charset="}, false, true, false},
		{"conflicting-json", buffered, []string{"text/event-stream"}, false, false, false},
		{"blocked-json", buffered, nil, false, false, true},
		{"wrong-json", complete, nil, false, false, false},
		{"invalid-json", `{"error":{"message":"` + secretKey + `"}}`, nil, false, false, false},
		{"html", "<html>" + secretKey + "</html>\n\n", []string{"text/event-stream"}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			target := provider(t, func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header()["Content-Type"] = tc.headers
				_, _ = io.WriteString(w, tc.body)
			})
			w := recorder()
			result := Forward(t.Context(), w, []byte(fmt.Sprintf(`{"stream":%t}`, tc.stream)), target, func(c Call) error {
				if tc.blocked {
					return errors.New(secretKey)
				}
				return nil
			})
			if result.Completed != tc.ok || attempts.Load() != 1 || strings.Contains(w.Body.String(), secretKey) {
				t.Fatalf("unexpected result %+v, body %s", result, w.Body.String())
			}
			if tc.blocked && (result.Reason != "tool_call_blocked" || strings.Contains(w.Body.String(), "call_2")) {
				t.Fatal("tool admission bypassed", result)
			}
			if tc.ok && (len(result.Calls) != 1 || w.Body.String() != strings.TrimPrefix(tc.body, "\xef\xbb\xbf")) {
				t.Fatal("response framing or admitted tool was altered", result)
			}
		})
	}
}

func TestCallCannotBypassGate(t *testing.T) {
	tests := []struct {
		name, body, reason string
		admitted           int
	}{
		{"first_item_denied", itemEvent("done", 0, funcItem), "tool_call_blocked", 0},
		{"terminal_only_denied", terminal("completed", customItem), "tool_call_blocked", 0},
		{"unknown_delta", sse("response.custom_tool_call_input.delta", `"output_index":0,"item_id":"ct_1","delta":"write"`), "upstream_stream_interrupted", 0},
		{"missing_id", itemEvent("done", 0, strings.ReplaceAll(funcItem, `"call_id":"call_1",`, "")), "upstream_stream_interrupted", 0},
		{"wrong_event_name", strings.Replace(itemEvent("done", 0, funcItem), "event: response.output_item.done", "event: response.output_text.delta", 1), "upstream_stream_interrupted", 0},
		{"unknown_event_with_item", sse("response.output_text.delta", `"delta":"x","item":`+funcItem), "upstream_stream_interrupted", 0},
		{"nested_response_in_item", sse("response.output_item.done", `"output_index":0,"item":`+funcItem+`,"response":{"id":"resp_test","output":[`+customItem+`]}`), "upstream_stream_interrupted", 0},
		{"ambiguous_type", strings.Replace(itemEvent("done", 0, funcItem), `"type":"function_call"`, `"TYPE":"message","type":"function_call"`, 1), "upstream_stream_interrupted", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			w := recorder()
			r := Forward(t.Context(), w, []byte(request), stream(t, test.body), func(Call) error { return errors.New("private error") })
			if r.Completed || r.Reason != test.reason || r.Status == 200 || len(r.Calls) != test.admitted ||
				strings.Contains(w.Body.String(), "private error") || strings.Contains(w.Body.String(), "call_1") ||
				strings.Contains(w.Body.String(), "call_2") {
				t.Fatalf("result %+v body %s", r, w.Body.String())
			}
		})
	}
}

func TestDuplicateOrConflictingCall(t *testing.T) {
	base := itemEvent("done", 0, funcItem)
	for _, tail := range []string{
		itemEvent("done", 1, strings.Replace(funcItem, "fc_1", "fc_other", 1)),
		itemEvent("done", 0, funcItem),
		itemEvent("added", 0, funcItem),
		terminal("completed", strings.Replace(funcItem, "lookup", "write", 1)),
		terminal("completed", strings.Replace(funcItem, `"arguments":"{}"`, `"arguments":"{ \\"a\\": 1 }"`, 1)),
		terminal("completed", ""),
		sse("response.function_call_arguments.delta", `"item_id":"fc_1","output_index":0,"delta":"stuff"`),
	} {
		t.Run(tail[:min(len(tail), 40)], func(t *testing.T) {
			var admits int
			w := recorder()
			r := Forward(t.Context(), w, []byte(request), stream(t, base+tail), func(Call) error { admits++; return nil })
			if r.Completed || r.Reason != "upstream_stream_interrupted" || admits != 1 || len(r.Calls) != 1 ||
				!strings.HasPrefix(w.Body.String(), base) || !strings.Contains(w.Body.String(), "event: error") ||
				strings.Contains(w.Body.String(), "response.completed") {
				t.Fatalf("duplicate exposed: %+v %s", r, w.Body.String())
			}
		})
	}
}

func TestTerminalRequiredAndErrorsSanitized(t *testing.T) {
	empty := sse("response.created", `"response":{"id":"resp_test","status":"in_progress","output":[]}`)
	for _, test := range []struct {
		name, tail, reason string
		status             int
		usage              bool
	}{
		{"eof", "", "upstream_stream_interrupted", 200, false},
		{"done-only", "data: [DONE]\n\n", "upstream_stream_interrupted", 200, false},
		{"torn-terminal", strings.TrimSuffix(terminal("completed", ""), "\r\n"), "upstream_stream_interrupted", 200, false},
		{"failed", terminal("failed", ""), "upstream_response_failed", 200, true},
		{"incomplete", terminal("incomplete", ""), "upstream_response_incomplete", 200, true},
		{"error", sse("error", `"code":"provider","message":"private provider data"`), "upstream_response_failed", 200, false},
		{"wrong-id", strings.Replace(terminal("completed", ""), "resp_test", "other_id", 1), "upstream_stream_interrupted", 200, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := recorder()
			r := Forward(t.Context(), w, []byte(request), stream(t, empty+test.tail), nil)
			if r.Completed || r.Status != test.status || r.Reason != test.reason || r.UsageKnown != test.usage ||
				r.FirstMS != 0 || !strings.Contains(w.Body.String(), "event: error") ||
				strings.Contains(w.Body.String(), "private provider data") {
				t.Fatalf("result %+v body %s", r, w.Body.String())
			}
		})
	}
}

func TestFirstUsefulOutputAndMissingUsage(t *testing.T) {
	target := provider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": heartbeat\n\n"+sse("response.output_text.delta", `"delta":" "`))
		w.(http.Flusher).Flush()
		time.Sleep(35 * time.Millisecond)
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\ndata: \"delta\":\"hello\"}\n\n")
		_, _ = io.WriteString(w, sse("response.completed", `"response":{"id":"resp_test","status":"completed","output":[]}`))
	})
	w := recorder()
	r := Forward(t.Context(), w, []byte(request), target, nil)
	if !r.Completed || !r.HasText || r.FirstMS < 25 || r.UsageKnown || r.Finish != "stop" {
		t.Fatalf("%+v", r)
	}
}

func TestOneAttemptNoRedirectOrErrorLeak(t *testing.T) {
	for _, status := range []int{503, 307} {
		var calls atomic.Int32
		target := provider(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "private upstream error "+secretKey)
		})
		w := recorder()
		r := Forward(t.Context(), w, []byte(request), target, nil)
		if r.Completed || calls.Load() != 1 || strings.Contains(w.Body.String(), secretKey) || r.Reason != "upstream_http_error" || w.Header().Get("Location") != "" {
			t.Fatal("upstream failure not isolated")
		}
	}
}

type cancelWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w cancelWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(p)
	w.cancel()
	return n, err
}
func TestClientCancelClosesUpstream(t *testing.T) {
	closed := make(chan struct{})
	target := provider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ":heartbeat\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(closed)
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	w := cancelWriter{recorder(), cancel}
	res := Forward(ctx, w, []byte(request), target, nil)
	if res.Completed || res.Reason != "client_disconnected" {
		t.Fatalf("result %+v", res)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("upstream did not cancel")
	}
}

func TestBounds(t *testing.T) {
	w := recorder()
	target := stream(t, "data: "+strings.Repeat("x", maxEvent)+"\n\n")
	r := Forward(t.Context(), w, []byte(request), target, nil)
	if r.Completed || r.Reason != "upstream_stream_interrupted" || w.Body.Len() > 1024 {
		t.Fatal("unbounded event exposed")
	}
	// Reject duplicate request fields before contacting a provider.
	var calls atomic.Int32
	target = provider(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	w = recorder()
	r = Forward(t.Context(), w, []byte(`{"model":"a","model":"b"}`), target, nil)
	if r.Status != 400 || calls.Load() != 0 || bytes.Contains(w.Body.Bytes(), []byte(secretKey)) {
		t.Fatal("malformed request admitted")
	}
}
