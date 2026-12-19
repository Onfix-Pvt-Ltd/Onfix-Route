package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func nativeMessageBody(stream bool) object {
	return object{"model": "auto", "max_tokens": 16, "stream": stream, "messages": []object{{"role": "user", "content": "private-message"}}}
}

func nativeToolBody() object {
	b := nativeMessageBody(true)
	b["tools"] = []object{{"name": "Read", "input_schema": object{"type": "object", "properties": object{}}}}
	return b
}

func nativeReplayBody(id string) object {
	b := nativeToolBody()
	b["messages"] = append(b["messages"].([]object),
		object{"role": "assistant", "content": []object{{"type": "tool_use", "id": id, "name": "Read", "input": object{}}}},
		object{"role": "user", "content": []object{{"type": "tool_result", "tool_use_id": id, "content": "private-result"}}})
	return b
}

func writeNativeMessages(w http.ResponseWriter, tool, id, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(name, raw string) { fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, raw) }
	emit("message_start", `{"type":"message_start","message":{"id":"msg_check","type":"message","role":"assistant","model":"native-test","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":0,"cache_creation_input_tokens":2,"cache_read_input_tokens":3}}}`)
	emit("ping", `{"type":"ping"}`)
	reason := "end_turn"
	if tool != "" {
		reason = "tool_use"
		emit("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":%q,"name":%q,"input":{}}}`, id, tool))
		emit("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}`)
	} else {
		emit("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		emit("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, text))
	}
	emit("content_block_stop", `{"type":"content_block_stop","index":0}`)
	emit("message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":7}}`, reason))
	emit("message_stop", `{"type":"message_stop"}`)
}

func TestNativeMessagesGatewayLifecycle(t *testing.T) {
	f := setup(t, t.TempDir())
	var counts, generations atomic.Int32
	var lastBeta atomic.Bool
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("X-Api-Key") != "private-provider-key" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-LLMR-Session") != "" || r.Header.Get("X-Claude-Code-Session-Id") != "" || r.Header.Get("Anthropic-Version") != "2023-06-01" {
			t.Errorf("unexpected native provider request %s %s %v", r.Method, r.URL, r.Header)
		}
		var req struct {
			Model    string
			Stream   bool
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools      []struct{ Name string }
			ToolChoice struct{ Type, Name string } `json:"tool_choice"`
			System     json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "native-test" || len(req.Messages) == 0 {
			t.Errorf("invalid forwarded request %+v %v", req, err)
		}
		if r.URL.RawQuery == "beta=true" && len(req.System) != 0 {
			lastBeta.Store(true)
			if r.Header.Get("Anthropic-Beta") != "interleaved-thinking-2025-05-14,context-1m-2025-08-07" || !strings.Contains(string(req.System), "private-system") {
				t.Errorf("beta request lost its inputs %s %v", req.System, r.Header)
			}
		}
		switch r.URL.Path {
		case "/v1/messages/count_tokens":
			counts.Add(1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"input_tokens":14,"provider_internal":"private-upstream-metadata"}`)
		case "/v1/messages":
			generations.Add(1)
			if req.ToolChoice.Name == "llmr_check" {
				if !req.Stream || len(req.Tools) != 1 || req.Tools[0].Name != "llmr_check" {
					t.Errorf("invalid verification tool request %+v", req)
				}
				writeNativeMessages(w, "llmr_check", "toolu_probe", "")
			} else if len(req.Messages) == 1 && len(req.Tools) == 1 && req.Tools[0].Name == "Read" {
				writeNativeMessages(w, "Read", "toolu_session", "")
			} else if req.Stream {
				if len(req.Messages) > 1 {
					last := req.Messages[len(req.Messages)-1]
					if last.Role != "user" || !strings.Contains(string(last.Content), `"type":"tool_result"`) {
						t.Errorf("missing native tool result replay %+v", last)
					}
				}
				writeNativeMessages(w, "", "", "ready")
			} else {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"msg_json","type":"message","role":"assistant","model":"native-test","content":[{"type":"text","text":"private-plain-response"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":7,"cache_creation_input_tokens":2,"cache_read_input_tokens":3}}`)
			}
		default:
			t.Errorf("unexpected upstream route %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer stub.Close()
	secret := "private-provider-key"
	inputRate, outputRate := 2.0, 4.0
	id := f.add(ModelInput{Protocol: "messages", Kind: "custom", Model: "native-test", BaseURL: stub.URL + "/v1", Secret: &secret, InputRate: &inputRate, OutputRate: &outputRate, DeadlineSeconds: 10})
	f.send("/admin/pin", f.admin, object{"id": id}, 409)
	f.send("/admin/verify", f.admin, object{"id": id}, 200)
	if counts.Load() != 1 || generations.Load() != 2 || f.state().Pinned != "demo" {
		t.Fatalf("verification attempts count %d generations %d pin %s", counts.Load(), generations.Load(), f.state().Pinned)
	}
	f.send("/admin/pin", f.admin, object{"id": id}, 200)
	const path = "/v1/messages"
	version := []string{"Anthropic-Version", "2023-06-01"}
	f.send(path, "", nativeMessageBody(false), 401, version...)
	f.send(path, f.store.key, nativeMessageBody(false), 400)
	f.send(path, f.store.key, nativeMessageBody(false), 401, "Anthropic-Version", "2023-06-01", "X-Api-Key", f.store.key)
	f.send(path+"?unrecognized=yes", f.store.key, nativeMessageBody(false), 400, version...)
	f.send(path, f.store.key, nativeToolBody(), 400, version...)
	tooLarge := nativeMessageBody(false)
	tooLarge["max_tokens"] = 0
	f.send(path, f.store.key, tooLarge, 400, version...)
	if generations.Load() != 2 || counts.Load() != 1 {
		t.Fatal("invalid requests dispatched to provider")
	}
	countBody := nativeMessageBody(false)
	delete(countBody, "max_tokens")
	delete(countBody, "stream")
	countBody["system"] = []object{{"type": "text", "text": "private-system", "cache_control": object{"type": "ephemeral"}}}
	count := f.send(path+"/count_tokens?beta=true", "", countBody, 200, "X-Api-Key", f.store.key, "Anthropic-Version", "2023-06-01", "Anthropic-Beta", "interleaved-thinking-2025-05-14,context-1m-2025-08-07")
	if count != `{"input_tokens":14}` || !lastBeta.Load() {
		t.Fatal("count response or beta preservation failed", count)
	}
	plain := f.send(path, f.store.key, nativeMessageBody(false), 200, version...)
	if !strings.Contains(plain, "private-plain-response") || !strings.Contains(plain, `"stop_reason":"end_turn"`) {
		t.Fatal("invalid native JSON response", plain)
	}
	seenCount, seenGeneration := false, false
	for _, receipt := range f.state().Receipts {
		if receipt.Protocol == "messages" && receipt.Scope == "count" && receipt.Status == "completed" && receipt.Input == 14 && receipt.Output == 0 && receipt.Cost == nil && receipt.Known && receipt.Attempts == 1 {
			seenCount = true
		}
		if receipt.Protocol == "messages" && receipt.Scope == "request" && receipt.Status == "completed" && receipt.Input == 10 && receipt.Output == 7 && receipt.Known && receipt.Cost != nil && math.Abs(*receipt.Cost-0.000048) < 1e-12 && receipt.Attempts == 1 {
			seenGeneration = true
		}
	}
	if !seenCount || !seenGeneration {
		t.Fatal("missing token-count or generation receipt", f.state().Receipts)
	}
	sessionHeaders := []string{"Anthropic-Version", "2023-06-01", "X-LLMR-Session", "private-session"}
	tool := f.send(path, f.store.key, nativeToolBody(), 200, sessionHeaders...)
	if !strings.Contains(tool, "toolu_session") || !strings.Contains(tool, "event: message_stop") {
		t.Fatal("native tool stream incomplete", tool)
	}
	sessions := f.state().Sessions
	if len(sessions) != 1 || sessions[0].Protocol != "messages" || len(sessions[0].Calls) != 1 || sessions[0].Calls[0] != "toolu_session" {
		t.Fatal("tool not journaled", sessions)
	}
	f.send(path, f.store.key, nativeToolBody(), 409, sessionHeaders...)
	f.send(path, f.store.key, nativeReplayBody("toolu_unknown"), 409, sessionHeaders...)
	malformed := nativeReplayBody("toolu_session")
	malformed["messages"] = malformed["messages"].([]object)[:2]
	f.send(path, f.store.key, malformed, 400, sessionHeaders...)
	reply := f.send(path, f.store.key, nativeReplayBody("toolu_session"), 200, sessionHeaders...)
	if !strings.Contains(reply, `"text":"ready"`) || !strings.Contains(reply, "event: message_stop") {
		t.Fatal("the second native turn did not complete", reply)
	}
	f.send(path, f.store.key, nativeReplayBody("toolu_session"), 409, sessionHeaders...)
	if generations.Load() != 5 || counts.Load() != 2 || len(f.state().Sessions[0].Calls) != 0 {
		t.Fatal("unexpected provider attempts or pending calls", counts.Load(), generations.Load(), f.state().Sessions)
	}
	job, err := f.jobs.load(sessions[0].ID)
	if err != nil || job == nil {
		t.Fatal(err, job)
	}
	past := time.Now().Add(-time.Second)
	job.Deadline = &past
	if err := f.jobs.save(job, true); err != nil {
		t.Fatal(err)
	}
	newTurn := nativeMessageBody(true)
	newTurn["messages"] = []object{{"role": "user", "content": "new-turn"}}
	f.send(path, f.store.key, newTurn, 408, sessionHeaders...)
	if generations.Load() != 5 || strings.Contains(f.send("/admin/state", f.admin, nil, 200), "private-") {
		t.Fatal("expired request dispatched or private data escaped in state")
	}
	f.send(path, f.store.key, nativeMessageBody(false), 200, "Anthropic-Version", messagesVersion, "X-LLMR-Task", "private-rated-message")
	rating := OutcomeRequest{DecisionID: f.state().Receipts[0].ID, TaskID: "private-rated-message", EvaluatorVersion: "client-v1", Result: "helpful"}
	if ack := submitOutcome(f, f.store.key, rating); ack.Counted || ack.Source != "rating" {
		t.Fatal("invalid Messages outcome")
	}
	f.send(path+"/count_tokens", f.store.key, countBody, 200, "Anthropic-Version", messagesVersion, "X-LLMR-Task", "private-count")
	rating.DecisionID, rating.TaskID = f.state().Receipts[0].ID, "private-count"
	f.send("/llmr/v1/outcomes", f.store.key, rating, 404)
}
