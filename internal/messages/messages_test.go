package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"llmr.local/internal/relay"
	"llmr.local/internal/responses"
)

func targetFor(t *testing.T, handler http.HandlerFunc) relay.Target {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return relay.Target{BaseURL: server.URL + "/v1", Model: "deployment", Key: "provider-secret", Client: server.Client()}
}

func fixture(t *testing.T, media, data string) relay.Target {
	t.Helper()
	return targetFor(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", media)
		fmt.Fprint(w, data)
	})
}

func TestCountForwardsNativeRequestAndSanitizesResponse(t *testing.T) {
	body := `{"model":"selected","messages":[{"role":"user","content":"hello"}],"tools":[{"name":"tool","input_schema":{"type":"object","properties":{"A":{"type":"string"},"a":{"type":"number"}}}}],"system":[{"type":"text","text":"instructions","cache_control":{"type":"ephemeral"}}]}`
	var original map[string]any
	_ = json.Unmarshal([]byte(body), &original)
	original["model"] = "deployment"
	seen := 0
	target := targetFor(t, func(w http.ResponseWriter, r *http.Request) {
		seen++
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages/count_tokens" || r.URL.RawQuery != "beta=true" {
			t.Errorf("unexpected destination %s %s", r.Method, r.URL)
		}
		if r.Header.Get("x-api-key") != "provider-secret" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("x-untrusted") != "" || r.Header.Get("Accept") != "application/json" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected headers %v", r.Header)
		}
		if r.Header.Get("anthropic-version") != "2023-06-01" || !reflect.DeepEqual(r.Header.Values("anthropic-beta"), []string{"beta-one", "beta-two"}) {
			t.Errorf("native headers not passed %v", r.Header)
		}
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, original) {
			t.Errorf("payload mismatch: %v %v", err, got)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Secret", "private")
		fmt.Fprint(w, `{"input_tokens":14,"provider_internal":"private"}`)
	})
	jar, _ := cookiejar.New(nil)
	parsed, _ := url.Parse(target.BaseURL)
	jar.SetCookies(parsed, []*http.Cookie{{Name: "private", Value: "jar-secret", Path: "/"}})
	target.Client.Jar = jar
	headers := http.Header{}
	headers.Set("Authorization", "Bearer gateway-secret")
	headers.Set("x-api-key", "gateway-key")
	headers.Set("Cookie", "private=client-secret")
	headers.Set("x-untrusted", "private")
	headers.Set("anthropic-version", "2023-06-01")
	headers.Add("anthropic-beta", "beta-one")
	headers.Add("anthropic-beta", "beta-two")
	w := httptest.NewRecorder()
	result := Forward(context.Background(), w, []byte(body), target, headers, "beta=true", true, func(responses.Call) error {
		t.Error("count must not admit tools")
		return nil
	})
	if seen != 1 || !result.Completed || result.Input != 14 || result.Output != 0 || !result.UsageKnown || result.HasText || len(result.Calls) != 0 || w.Code != 200 || w.Body.String() != `{"input_tokens":14}` || w.Header().Get("Secret") != "" {
		t.Fatalf("result %+v response %s headers %v attempts %d", result, w.Body.String(), w.Header(), seen)
	}
}

const messageStart = `{"type":"message_start","message":{"type":"message","id":"msg_1","role":"assistant","model":"deployment","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":0,"cache_creation_input_tokens":2,"cache_read_input_tokens":3}}}`

func event(name, payload string) string {
	return "event: " + name + "\r\ndata: " + payload + "\r\n\r\n"
}

func finish(reason string) string {
	return event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"`+reason+`","stop_sequence":null},"usage":{"output_tokens":7}}`) +
		event("message_stop", `{"type":"message_stop"}`)
}

func textSequence(index int) string {
	return event("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"text","text":""}}`, index)) +
		event("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":"hello"}}`, index)) +
		event("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, index))
}

func toolStart(index int, id string) string {
	return event("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","id":%q,"name":"Read","input":{}}}`, index, id))
}

func toolDelta(index int, delta string) string {
	return event("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"input_json_delta","partial_json":%q}}`, index, delta))
}

func stopBlock(index int) string {
	return event("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, index))
}

func TestStreamingValidNativeEventsAndAdmission(t *testing.T) {
	prefix := event("ping", `{"type":"ping"}`) + event("message_start", messageStart) +
		event("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`) +
		event("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reasoning"}}`) +
		event("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`) + stopBlock(0) +
		event("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque"}}`) + stopBlock(1) +
		textSequence(2)
	toolFrames := toolStart(3, "toolu_secret") + toolDelta(3, `{"path":`) +
		event("ping", `{"type":"ping"}`) + toolDelta(3, `"file.txt"}`) + stopBlock(3)
	complete := prefix + toolFrames + finish("tool_use")
	w := httptest.NewRecorder()
	call := responses.Call{ID: "toolu_secret", Type: "tool_use", Name: "Read"}
	var seen []responses.Call
	target := fixture(t, "text/event-stream; charset=utf-8", complete)
	result := Forward(context.Background(), w, []byte(`{"model":"alias","stream":true}`), target, nil, "", false, func(c responses.Call) error {
		if w.Body.String() != prefix {
			t.Errorf("tool data escaped before ledger callback: %s", w.Body.String())
		}
		seen = append(seen, c)
		return nil
	})
	if !result.Completed || result.Reason != "ok" || result.Finish != "tool_use" || result.Status != 200 || !result.UsageKnown || result.Input != 10 || result.Output != 7 || !result.HasText || result.FirstMS <= 0 || !reflect.DeepEqual(seen, []responses.Call{call}) || !reflect.DeepEqual(result.Calls, seen) || w.Body.String() != complete || !w.Flushed {
		t.Fatalf("unexpected result %+v seen %v response %s", result, seen, w.Body.String())
	}
}

func TestMalformedToolStreamsNeverExposeIDOrInput(t *testing.T) {
	prefix := event("message_start", messageStart) + textSequence(0)
	validTool := toolStart(1, "toolu_hidden") + toolDelta(1, `{"secret":"private"}`) + stopBlock(1)
	for name, suffix := range map[string]string{
		"wrong-index":          toolStart(1, "toolu_hidden") + toolDelta(2, `{"secret":"private"}`),
		"malformed-json":       toolStart(1, "toolu_hidden") + toolDelta(1, `{"secret":"private"`) + stopBlock(1) + finish("tool_use"),
		"nonobject-input":      toolStart(1, "toolu_hidden") + toolDelta(1, `["private"]`) + stopBlock(1) + finish("tool_use"),
		"duplicate-json":       toolStart(1, "toolu_hidden") + toolDelta(1, `{"secret":"private","secret":"other"}`) + stopBlock(1) + finish("tool_use"),
		"duplicate-id":         validTool + toolStart(2, "toolu_hidden") + stopBlock(2) + finish("tool_use"),
		"missing-block-stop":   toolStart(1, "toolu_hidden") + toolDelta(1, `{"secret":"private"}`) + finish("tool_use"),
		"missing-message-stop": validTool + event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}`),
		"missing-final-usage":  validTool + event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{}}`) + event("message_stop", `{"type":"message_stop"}`),
		"incorrect-finish":     validTool + finish("end_turn"),
		"upstream-error":       validTool + event("error", `{"type":"error","error":{"type":"api_error","message":"private"}}`),
		"incomplete-terminal":  validTool + strings.TrimSuffix(finish("tool_use"), "\r\n"),
		"unexpected-event":     validTool + event("unknown", `{"type":"unknown","tool_use":{"id":"toolu_hidden"}}`) + finish("tool_use"),
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			result := Forward(context.Background(), w, []byte(`{"stream":true}`), fixture(t, "text/event-stream", prefix+suffix), nil, "", false, func(responses.Call) error {
				t.Error("invalid stream must not admit a tool")
				return nil
			})
			if result.Completed || result.Reason != "upstream_stream_interrupted" || len(result.Calls) != 0 || !strings.HasPrefix(w.Body.String(), prefix+"event: error\n") || strings.Contains(w.Body.String(), "toolu_hidden") || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), `"type":"message_stop"`) {
				t.Fatalf("unexpected result %+v body %s", result, w.Body.String())
			}
		})
	}
}

func TestBlockedToolStreamDoesNotExposeAnyCalls(t *testing.T) {
	prefix := event("message_start", messageStart)
	data := prefix + toolStart(0, "toolu_1") + stopBlock(0) + toolStart(1, "toolu_2") + toolDelta(1, `{"private":"input"}`) + stopBlock(1) + finish("tool_use")
	w := httptest.NewRecorder()
	var seen []responses.Call
	result := Forward(context.Background(), w, []byte(`{"stream":true}`), fixture(t, "text/event-stream", data), nil, "", false, func(call responses.Call) error {
		seen = append(seen, call)
		if w.Body.String() != prefix {
			t.Error("tool escaped before all calls were admitted")
		}
		if call.ID == "toolu_2" {
			return errors.New("private database error")
		}
		return nil
	})
	if result.Completed || result.Reason != "tool_call_blocked" || len(seen) != 2 || len(result.Calls) != 1 || strings.Contains(w.Body.String(), "toolu_") || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "event: error") {
		t.Fatalf("result %+v calls %v body %s", result, seen, w.Body.String())
	}
}

func TestBareCRStreamIsValidatedAndPreserved(t *testing.T) {
	prefix := event("message_start", messageStart)
	data := prefix + toolStart(0, "toolu_cr") + stopBlock(0) + finish("tool_use")
	data = strings.ReplaceAll(data, "\r\n", "\r")
	prefix = strings.ReplaceAll(prefix, "\r\n", "\r")
	w := httptest.NewRecorder()
	result := Forward(context.Background(), w, []byte(`{"stream":true}`), fixture(t, "text/event-stream", data), nil, "", false, func(call responses.Call) error {
		if w.Body.String() != prefix || call.ID != "toolu_cr" {
			t.Errorf("bare CR bypassed validation: %+v %s", call, w.Body.String())
		}
		return nil
	})
	if !result.Completed || w.Body.String() != data {
		t.Fatalf("result %+v body %q", result, w.Body.String())
	}
	// A comment followed by CR-only tool frames must not bypass admission.
	w = httptest.NewRecorder()
	data = ": heartbeat\r" + data
	result = Forward(context.Background(), w, []byte(`{"stream":true}`), fixture(t, "text/event-stream", data), nil, "", false, nil)
	if result.Completed || result.Reason != "tool_call_blocked" || strings.Contains(w.Body.String(), "toolu_cr") {
		t.Fatalf("result %+v body %q", result, w.Body.String())
	}
}

func TestBufferedMessagePreservesNativeJSON(t *testing.T) {
	data := `{"id":"msg_2","type":"message","role":"assistant","model":"deployment","content":[{"type":"thinking","thinking":"reasoning","signature":"signed"},{"type":"text","text":"hello"},{"type":"tool_use","id":"toolu_1","name":"Read","input":{"path":"private"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":7,"cache_creation_input_tokens":2,"cache_read_input_tokens":3}}`
	target := fixture(t, "application/json", data)
	w := httptest.NewRecorder()
	result := Forward(context.Background(), w, []byte(`{"model":"alias"}`), target, nil, "", false, func(call responses.Call) error {
		if w.Body.Len() != 0 || call != (responses.Call{ID: "toolu_1", Type: "tool_use", Name: "Read"}) {
			t.Errorf("premature output or invalid call: %s %+v", w.Body, call)
		}
		return nil
	})
	if !result.Completed || result.Finish != "tool_use" || result.Input != 10 || result.Output != 7 || !result.HasText || !result.UsageKnown || len(result.Calls) != 1 || w.Body.String() != data {
		t.Fatalf("unexpected result %+v body %s", result, w.Body.String())
	}
	for _, invalid := range []string{
		strings.Replace(data, `"path":"private"`, `"p":"private","p":"other"`, 1),
		strings.Replace(data, `"input":{"path":"private"}`, `"input":[]`, 1),
		strings.Replace(data, `"stop_reason":"tool_use"`, `"stop_reason":"end_turn"`, 1),
		strings.Replace(data, `"input_tokens":5`, `"input_tokens":-1`, 1),
	} {
		w := httptest.NewRecorder()
		result := Forward(context.Background(), w, []byte(`{}`), fixture(t, "application/json", invalid), nil, "", false, func(responses.Call) error {
			t.Error("invalid message must not admit a tool")
			return nil
		})
		if result.Completed || w.Code != 502 || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "toolu_") {
			t.Fatalf("unexpected result %+v body %s", result, w.Body.String())
		}
	}
	w = httptest.NewRecorder()
	result = Forward(context.Background(), w, []byte(`{}`), target, nil, "", false, nil)
	if result.Completed || result.Reason != "tool_call_blocked" || w.Code != 409 || strings.Contains(w.Body.String(), "toolu_") {
		t.Fatalf("unexpected blocked result %+v body %s", result, w.Body.String())
	}
}

func TestProviderMediaCompatibility(t *testing.T) {
	const buffered = `{"id":"msg_2","type":"message","role":"assistant","model":"deployment","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"path":"private"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":7}}`
	const count = `{"input_tokens":14}`
	prefix := event("message_start", messageStart)
	complete := prefix + toolStart(0, "toolu_1") + toolDelta(0, `{"path":"private"}`) + stopBlock(0) + finish("tool_use")
	for _, tc := range []struct {
		name, body                 string
		headers                    []string
		stream, count, ok, blocked bool
	}{
		{"missing-stream", "\xef\xbb\xbf\r\n" + complete, nil, true, false, true, false},
		{"plain-stream", complete, []string{"text/plain"}, true, false, true, false},
		{"malformed-stream", complete, []string{"text/event-stream; charset="}, true, false, true, false},
		{"conflicting-stream", complete, []string{"application/json"}, true, false, false, false},
		{"truncated-stream", prefix, []string{"text/plain"}, true, false, false, false},
		{"wrong-stream", buffered, nil, true, false, false, false},
		{"blocked-stream", complete, []string{"text/plain"}, true, false, false, true},
		{"missing-json", "\xef\xbb\xbf\r\n" + buffered, nil, false, false, true, false},
		{"plain-json", buffered, []string{"text/plain"}, false, false, true, false},
		{"malformed-json", buffered, []string{"application/json; charset="}, false, false, true, false},
		{"conflicting-json", buffered, []string{"text/event-stream"}, false, false, false, false},
		{"blocked-json", buffered, nil, false, false, false, true},
		{"wrong-json", complete, nil, false, false, false, false},
		{"count-missing", "\xef\xbb\xbf\r\n" + count, nil, false, true, true, false},
		{"count-binary", count, []string{"application/octet-stream"}, false, true, true, false},
		{"count-conflicting", count, []string{"text/html"}, false, true, false, false},
		{"count-error", `{"input_tokens":14,"error":{"message":"private"}}`, nil, false, true, false, false},
		{"count-invalid", `{"input_tokens":-1}`, nil, false, true, false, false},
		{"html", "<html>private</html>\n\n", []string{"text/event-stream"}, true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := targetFor(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = tc.headers
				_, _ = io.WriteString(w, tc.body)
			})
			w := httptest.NewRecorder()
			result := Forward(t.Context(), w, []byte(fmt.Sprintf(`{"stream":%t}`, tc.stream)), target, nil, "", tc.count, func(c responses.Call) error {
				if tc.blocked {
					return errors.New("private")
				}
				return nil
			})
			if result.Completed != tc.ok || !tc.ok && strings.Contains(w.Body.String(), "private") {
				t.Fatalf("unexpected result %+v, body %s", result, w.Body.String())
			}
			if tc.blocked && (result.Reason != "tool_call_blocked" || strings.Contains(w.Body.String(), "toolu_1")) {
				t.Fatal("tool admission bypassed", result)
			}
			if tc.ok && tc.count && (w.Body.String() != count || result.Input != 14) {
				t.Fatal("count response was altered", result)
			}
			if tc.ok && !tc.count && (len(result.Calls) != 1 || w.Body.String() != strings.TrimPrefix(tc.body, "\xef\xbb\xbf")) {
				t.Fatal("response framing or admitted tool was altered", result)
			}
		})
	}
}

func TestSingleUpstreamAttemptAndSanitizedError(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, 429, 529} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			seen := 0
			target := targetFor(t, func(w http.ResponseWriter, r *http.Request) {
				seen++
				w.Header().Set("Location", "/redirected")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				io.WriteString(w, `{"type":"error","error":{"type":"error","message":"provider-secret"}}`)
			})
			w := httptest.NewRecorder()
			result := Forward(context.Background(), w, []byte(`{"model":"alias"}`), target, nil, "", false, nil)
			wantStatus := status
			if status < 400 {
				wantStatus = 502
			}
			if result.Completed || result.Reason != "upstream_http_error" || seen != 1 || result.Status != wantStatus || w.Code != wantStatus || strings.Contains(w.Body.String(), "provider-secret") || !strings.Contains(w.Body.String(), `"type":"error"`) || w.Header().Get("Location") != "" {
				t.Fatalf("unexpected result %+v body %s attempts %d", result, w.Body.String(), seen)
			}
		})
	}
}
