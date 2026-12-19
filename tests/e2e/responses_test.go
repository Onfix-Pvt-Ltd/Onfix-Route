package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func nativeProvider(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var count atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model  string
			Tools  []struct{ Name string }
			Store  *bool
			Stream bool
			Input  json.RawMessage
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "native/model" || in.Store == nil || *in.Store || r.Header.Get("Authorization") != "" {
			t.Error("unexpected Responses dispatch")
			w.WriteHeader(400)
			return
		}
		number := count.Add(1)
		type obj = map[string]any
		output := "Native reply"
		if strings.Contains(string(in.Input), "function_call_output") {
			output = "ready"
		}
		item := obj{"type": "message", "id": "msg_1", "role": "assistant", "status": "completed", "content": []obj{{"type": "output_text", "text": output, "annotations": []string{}}}}
		if len(in.Tools) == 1 && in.Tools[0].Name == "llmr_check" {
			item = obj{"type": "function_call", "id": "fc_probe", "call_id": fmt.Sprintf("probe_%d", number), "name": "llmr_check", "status": "completed", "arguments": "{}"}
		}
		response := obj{"object": "response", "model": in.Model, "id": fmt.Sprintf("resp_%d", number), "created_at": 123, "status": "completed", "output": []obj{item}, "usage": obj{"input_tokens": 32, "output_tokens": 5, "total_tokens": 37}}
		if !in.Stream {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(o obj) {
			b, _ := json.Marshal(o)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", o["type"], b)
			w.(http.Flusher).Flush()
		}
		if len(in.Tools) == 1 && in.Tools[0].Name == "fixture_edit" {
			edit := obj{"type": "function_call", "id": "fc_edit", "name": "fixture_edit", "arguments": "{}", "call_id": "call_edit_01", "status": "completed"}
			emit(obj{"type": "response.output_item.done", "item": edit, "output_index": 0, "sequence_number": 1})
			return // Inject an interruption after a potentially actionable call.
		}
		if item["type"] == "message" {
			emit(obj{"type": "response.output_text.delta", "delta": output, "output_index": 0, "item_id": "msg_1", "content_index": 0, "sequence_number": 0})
		}
		emit(obj{"type": "response.output_item.done", "item": item, "output_index": 0, "sequence_number": 1})
		emit(obj{"type": "response.completed", "response": response, "sequence_number": 2})
	}))
	t.Cleanup(h.Close)
	return h.URL + "/v1", &count
}

func TestNativeClients(t *testing.T) {
	launch(t)
	base, count := nativeProvider(t)
	saved := cli(t, "add", "-url", base, "-model", "native/model", "-protocol", "responses", "-gpu-group", "local", "-budget-usd", "1", "-input-rate", "1", "-output-rate", "2", "-output-limit", "256", "-deadline-seconds", "60")
	var m struct{ ID string }
	if json.Unmarshal([]byte(saved), &m) != nil || m.ID == "" {
		t.Fatal("missing native connection")
	}
	cli(t, "verify", "-id", m.ID)
	cli(t, "pin", "-id", m.ID)
	if !strings.Contains(cli(t, "preview"), "native/model") || count.Load() != 2 {
		t.Fatal("bad native preview")
	}
	if !strings.Contains(cli(t, "test"), "matching tool output verified") || count.Load() != 4 {
		t.Fatal("native tool check failed")
	}
	if os.Getenv("LLMR_SDK_TESTS") != "1" {
		return
	}
	var state struct {
		URL string `json:"base_url"`
	}
	if json.Unmarshal([]byte(cli(t, "status")), &state) != nil {
		t.Fatal("no URL")
	}
	for _, args := range [][]string{{"python", "client.py"}, {"node", "client.cts"}} {
		child := exec.CommandContext(t.Context(), args[0], args[1])
		child.Env = append(os.Environ(), "LLMR_TEST_URL="+state.URL, "LLMR_TEST_KEY="+cli(t, "key"), "LLMR_TEST_RESPONSES=1", "NO_PROXY=127.0.0.1")
		out, err := child.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		t.Log(string(out))
	}
	if count.Load() != 8 {
		t.Fatal("unexpected upstream count", count.Load())
	}
}
