// Package agent exercises the installed Codex CLI against loopback providers.
// The original controls use a read-only tool. The Phase 3 fixture adds a
// constrained MCP write and verifies resume through the local gateway.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/eval/code"
	"llmr.local/eval/fixture"
)

type object = map[string]any

func TestCodexEdit(t *testing.T) {
	if os.Getenv("LLMR_CODEX_SMOKE") != "1" {
		t.Skip("set LLMR_CODEX_SMOKE=1 to exercise the installed Codex CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range code.Tasks() {
		t.Run(task.ID, func(t *testing.T) { exercise(t, exe, task) })
	}
}

func exercise(t *testing.T, exe string, task fixture.Task) {
	file, source, issue := code.Source(task.ID)
	repo, home := t.TempDir(), t.TempDir()
	path := filepath.Join(repo, filepath.FromSlash(file))
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	const callID = "call_llmr_01"
	var attempts atomic.Int32
	var paired atomic.Bool
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			var rpc struct {
				ID     json.RawMessage
				Method string
				Params struct{ Name string }
			}
			if json.NewDecoder(r.Body).Decode(&rpc) != nil {
				w.WriteHeader(400)
				return
			}
			var result object
			switch rpc.Method {
			case "initialize":
				result = object{"protocolVersion": "2025-06-18", "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "repo", "version": "1"}}
			case "tools/list":
				result = object{"tools": []object{{"name": "read_source", "description": "Read " + file, "annotations": object{"readOnlyHint": true}, "inputSchema": object{"type": "object", "properties": object{}}}}}
			case "tools/call":
				if rpc.Params.Name != "read_source" {
					w.WriteHeader(400)
					return
				}
				reads.Add(1)
				b, err := os.ReadFile(path)
				if err != nil {
					w.WriteHeader(500)
					return
				}
				result = object{"content": []object{{"type": "text", "text": string(b)}}}
			default:
				w.WriteHeader(202)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(object{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
			return
		}
		if r.URL.Path != "/v1/responses" || r.Method != "POST" {
			w.WriteHeader(404)
			return
		}
		var req struct {
			Tools  []struct{ Name, Type string } `json:"tools"`
			Stream bool                          `json:"stream"`
			Input  []struct {
				Type   string          `json:"type"`
				Call   string          `json:"call_id"`
				Output json.RawMessage `json:"output"`
			} `json:"input"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req) != nil || !req.Stream {
			w.WriteHeader(400)
			return
		}
		n := attempts.Add(1)
		if n > 2 {
			w.WriteHeader(400)
			return
		}
		id := fmt.Sprintf("resp_llmr_%d", n)
		w.Header().Set("Content-Type", "text/event-stream")
		seq := 0
		event := func(kind string, fields object) {
			fields["type"] = kind
			fields["sequence_number"] = seq
			seq++
			b, _ := json.Marshal(fields)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
			w.(http.Flusher).Flush()
		}
		event("response.created", object{"response": object{"id": id, "status": "in_progress", "object": "response", "output": []object{}}})
		var item object
		if n == 1 {
			item = object{"id": "fc_1", "type": "function_call", "namespace": "mcp__repo", "name": "read_source", "call_id": callID, "arguments": "{}", "status": "completed"}
			for _, tool := range req.Tools {
				if tool.Name == "mcp__repo__read_source" {
					delete(item, "namespace")
					item["name"] = tool.Name
				}
			}
		} else {
			for _, i := range req.Input {
				if i.Type == "function_call_output" && i.Call == callID {
					paired.Store(strings.Contains(string(i.Output), "package "+strings.Split(file, "/")[0]))
				}
			}
			item = object{"id": "msg_done", "type": "message", "role": "assistant", "content": []object{{"type": "output_text", "text": task.Example}}, "status": "completed"}
		}
		event("response.output_item.done", object{"item": item, "output_index": 0})
		event("response.completed", object{"response": object{"id": id, "object": "response", "output": []object{item}, "status": "completed", "usage": object{"input_tokens": 42, "output_tokens": 8, "total_tokens": 50}}})
	}))
	defer server.Close()

	// No inherited credentials or user profile. Limit test prompts to the
	// temporary repository and disable updater, search, analytics and retries.
	config := fmt.Sprintf(`model_provider = "fixture"
model = "gpt-5.1-codex"
check_for_update_on_startup = false
web_search = "disabled"
[analytics]
enabled = false
[model_providers.fixture]
name = "Loopback fixture"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
[mcp_servers.repo]
url = %q
`, server.URL+"/v1", server.URL+"/mcp")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "exec", "--skip-git-repo-check", "--ephemeral", "--no-subagents", "--sandbox", "read-only", "-o", filepath.Join(home, "answer.json"), "--color", "never", "Read "+file+" with read_source. Return only a JSON replacement expression. "+issue)
	cmd.Dir = repo
	for _, k := range []string{"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR", "PATHEXT", "COMSPEC", "SystemDrive"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home, "HOME="+home, "USERPROFILE="+home, "NO_PROXY=127.0.0.1", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1")
	out, runErr := cmd.CombinedOutput()
	if runErr != nil || attempts.Load() != 2 || !paired.Load() || reads.Load() != 1 {
		t.Fatalf("Codex exit %v, requests %d, paired %t\n%s", runErr, attempts.Load(), paired.Load(), out[max(0, len(out)-1000):])
	}
	answer, err := os.ReadFile(filepath.Join(home, "answer.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := task.Grade(string(answer)); err != nil {
		t.Fatal(err)
	}
	// The CLI returns the constrained edit. Only the test owns the temp file.
	var edit struct{ Replacement string }
	if err := json.Unmarshal(answer, &edit); err != nil {
		t.Fatal(err)
	}
	prefix, _, _ := strings.Cut(source, "\treturn ")
	changed := prefix + "\treturn " + edit.Replacement + "\n}\n"
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != changed || changed == source {
		t.Fatal("temporary edit failed")
	}
	t.Log("passed hidden checks, 2 Responses calls, 1 paired read result")
}
