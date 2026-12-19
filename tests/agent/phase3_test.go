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
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/eval/code"
	"llmr.local/eval/fixture"
)

func phase3Codex(t *testing.T) string {
	t.Helper()
	if os.Getenv("LLMR_CODEX_SMOKE") != "1" {
		t.Skip("set LLMR_CODEX_SMOKE=1 to exercise the installed Codex CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func phase3Write(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func phase3Env(t *testing.T, profile string) []string {
	t.Helper()
	var env []string
	for _, key := range []string{"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR", "PATHEXT", "COMSPEC", "SystemDrive"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return append(env, "CODEX_HOME="+profile, "HOME="+profile, "USERPROFILE="+profile,
		"NO_PROXY=127.0.0.1", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "ALL_PROXY=http://127.0.0.1:1")
}

func phase3SSE(w http.ResponseWriter, id string, items []object, complete bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	seq := 0
	event := func(kind string, data object) {
		data["type"] = kind
		data["sequence_number"] = seq
		seq++
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
		w.(http.Flusher).Flush()
	}
	event("response.created", object{"response": object{"id": id, "status": "in_progress", "object": "response", "output": []object{}}})
	for i, item := range items {
		event("response.output_item.done", object{"item": item, "output_index": i})
	}
	if complete {
		event("response.completed", object{"response": object{"id": id, "object": "response", "output": items, "status": "completed", "usage": object{"input_tokens": 42, "output_tokens": 8, "total_tokens": 50}}})
	}
}

func phase3Message(id, text string) object {
	return object{"id": id, "type": "message", "role": "assistant", "content": []object{{"type": "output_text", "text": text}}, "status": "completed"}
}

// Check the installed Codex client against a local provider using named profile
// overlays. Header values are compared in memory, never printed.
func TestCodexProfileHeaders(t *testing.T) {
	exe := phase3Codex(t)
	repo, profile := t.TempDir(), t.TempDir()
	var mu sync.Mutex
	var headers []http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Method != "POST" {
			w.WriteHeader(404)
			return
		}
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req) != nil || req.Model != "auto" || !req.Stream {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		headers = append(headers, r.Header.Clone())
		n := len(headers)
		mu.Unlock()
		phase3SSE(w, fmt.Sprintf("resp_%d", n), []object{phase3Message(fmt.Sprintf("msg_%d", n), "done")}, true)
	}))
	defer server.Close()
	phase3Write(t, filepath.Join(profile, "config.toml"), "check_for_update_on_startup = false\nweb_search = \"disabled\"\n[analytics]\nenabled = false\n")
	phase3Write(t, filepath.Join(profile, "llmr.config.toml"), fmt.Sprintf(`model_provider = "fixture"
model = "auto"
[model_providers.fixture]
name = "Loopback fixture"
base_url = %q
wire_api = "responses"
env_key = "LLMR_TEST_KEY"
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
http_headers = { "X-LLMR-Profile-Test" = "fixture" }
`, server.URL+"/v1"))
	invoke := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = repo
		cmd.Env = append(phase3Env(t, profile), "LLMR_TEST_KEY=synthetic-profile-key")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Codex exited %v: %s", err, strings.ReplaceAll(string(out[max(0, len(out)-1500):]), "synthetic-profile-key", "[redacted]"))
		}
	}
	invoke("exec", "-p", "llmr", "--skip-git-repo-check", "--no-subagents", "--sandbox", "read-only", "--color", "never", "Respond done.")
	invoke("-p", "llmr", "exec", "resume", "--last", "--skip-git-repo-check", "Respond done again.")
	mu.Lock()
	defer mu.Unlock()
	if len(headers) != 2 {
		t.Fatalf("expected 2 provider requests, got %d", len(headers))
	}
	for _, h := range headers {
		if h.Get("X-LLMR-Profile-Test") != "fixture" || h.Get("Authorization") != "Bearer synthetic-profile-key" {
			t.Fatal("named profile did not supply the test header and bearer")
		}
	}
	if headers[0].Get("Session-Id") == "" || headers[0].Get("Session-Id") != headers[1].Get("Session-Id") {
		t.Fatal("the resumed Codex invocation did not preserve its session identity")
	}
	keys := make([]string, 0, len(headers[0]))
	for key := range headers[0] {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if key == "Authorization" {
			continue
		}
		t.Logf("Codex request header %s (stable on resume: %v)", key, headers[0].Get(key) == headers[1].Get(key))
	}
}

type phase3Request struct {
	Model           string          `json:"model"`
	Stream          bool            `json:"stream"`
	Store           *bool           `json:"store"`
	MaxOutputTokens int             `json:"max_output_tokens"`
	ToolChoice      json.RawMessage `json:"tool_choice"`
	Tools           []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"tools"`
	Input json.RawMessage `json:"input"`
}

type phase3Input struct {
	Type   string          `json:"type"`
	Call   string          `json:"call_id"`
	Output json.RawMessage `json:"output"`
}

func (r phase3Request) items() []phase3Input {
	var items []phase3Input
	_ = json.Unmarshal(r.Input, &items)
	return items
}

type phase3Fixture struct {
	task                               fixture.Task
	repo, profile, file, source, issue string
	changed                            string
	server                             *httptest.Server
	editMu                             sync.Mutex
	writes                             atomic.Int32
	edits                              atomic.Int32
	paired                             atomic.Bool
	probes                             atomic.Int32
	agentCalls                         atomic.Int32
	resumed                            atomic.Bool
	expectGateway                      bool
}

func newPhase3Fixture(t *testing.T, gateway bool) *phase3Fixture {
	t.Helper()
	f := &phase3Fixture{task: code.Tasks()[0], repo: t.TempDir(), profile: t.TempDir(), expectGateway: gateway}
	file, source, issue := code.Source(f.task.ID)
	f.file = filepath.Join(f.repo, filepath.FromSlash(file))
	f.source, f.issue = source, issue
	f.changed = strings.Replace(source, "total > threshold", "total >= threshold", 1)
	if err := os.MkdirAll(filepath.Dir(f.file), 0700); err != nil {
		t.Fatal(err)
	}
	phase3Write(t, f.file, source)
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	searchConfig := "web_search = \"disabled\"\n"
	if gateway {
		// The real named overlay owns web-search policy in this case.
		searchConfig = ""
	}
	phase3Write(t, filepath.Join(f.profile, "config.toml"), fmt.Sprintf(`check_for_update_on_startup = false
%s[analytics]
enabled = false
[mcp_servers.repo]
url = %q
`, searchConfig, f.server.URL+"/mcp"))
	return f
}

func (f *phase3Fixture) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/mcp" {
		f.handleMCP(w, r)
		return
	}
	if r.URL.Path != "/v1/responses" || r.Method != "POST" {
		w.WriteHeader(404)
		return
	}
	var req phase3Request
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req) != nil || !req.Stream {
		w.WriteHeader(400)
		return
	}
	if !f.expectGateway && req.Model != "auto" || f.expectGateway && req.Model != "fixture" {
		w.WriteHeader(400)
		return
	}
	if f.expectGateway && r.Header.Get("Authorization") != "" {
		// No credential is configured for this provider. Forwarding the
		// inference key or another client's key must fail the test.
		w.WriteHeader(403)
		return
	}
	for _, item := range req.items() {
		if item.Type == "function_call_output" && strings.HasPrefix(item.Call, "call_probe") {
			if req.Store == nil || *req.Store || req.MaxOutputTokens != 128 || string(item.Output) != `"ready"` || item.Call != fmt.Sprintf("call_probe%d", f.probes.Load()) {
				w.WriteHeader(400)
				return
			}
			n := f.probes.Add(1)
			phase3SSE(w, fmt.Sprintf("resp_probe%d", n), []object{phase3Message(fmt.Sprintf("msg_probe%d", n), "ready")}, true)
			return
		}
	}
	for _, tool := range req.Tools {
		if tool.Name == "llmr_check" {
			var choice struct{ Type, Name string }
			if req.Store == nil || *req.Store || req.MaxOutputTokens != 128 || json.Unmarshal(req.ToolChoice, &choice) != nil || choice.Type != "function" || choice.Name != "llmr_check" {
				w.WriteHeader(400)
				return
			}
			n := f.probes.Add(1)
			item := object{"id": fmt.Sprintf("fc_probe%d", n), "type": "function_call", "name": "llmr_check", "call_id": fmt.Sprintf("call_probe%d", n), "arguments": "{}", "status": "completed"}
			phase3SSE(w, fmt.Sprintf("resp_probe%d", n), []object{item}, true)
			return
		}
	}
	n := f.agentCalls.Add(1)
	switch n {
	case 1, 4:
		item := object{"id": fmt.Sprintf("fc_edit%d", n), "type": "function_call", "namespace": "mcp__repo", "name": "fix_threshold", "call_id": "call_edit_01", "arguments": f.task.Example, "status": "completed"}
		for _, tool := range req.Tools {
			if tool.Name == "mcp__repo__fix_threshold" {
				delete(item, "namespace")
				item["name"] = tool.Name
			}
		}
		// The fourth request is a resumed session. An upstream failure
		// repeats the previously delivered edit and omits the terminal event.
		phase3SSE(w, fmt.Sprintf("resp_edit%d", n), []object{item}, n == 1)
	case 2:
		for _, item := range req.items() {
			if item.Type == "function_call_output" && item.Call == "call_edit_01" && strings.Contains(string(item.Output), "fixture applied") {
				f.paired.Store(true)
			}
		}
		phase3SSE(w, "resp_edited", []object{phase3Message("msg_edited", "The fixture has been edited.")}, true)
	case 3:
		for _, item := range req.items() {
			if item.Type == "function_call_output" && item.Call == "call_edit_01" {
				f.resumed.Store(true)
			}
		}
		phase3SSE(w, "resp_resumed", []object{phase3Message("msg_resumed", "The previous edit is complete.")}, true)
	default:
		w.WriteHeader(400)
	}
}

func (f *phase3Fixture) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	var rpc struct {
		ID     json.RawMessage
		Method string
		Params struct {
			Name      string
			Arguments struct{ Replacement string }
		}
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&rpc) != nil {
		w.WriteHeader(400)
		return
	}
	var result object
	switch rpc.Method {
	case "initialize":
		result = object{"protocolVersion": "2025-06-18", "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "repo", "version": "1"}}
	case "tools/list":
		result = object{"tools": []object{{
			"name": "fix_threshold", "description": "Apply the requested replacement to the return expression of the disposable shipping fixture",
			"annotations": object{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
			"inputSchema": object{"type": "object", "properties": object{"replacement": object{"type": "string"}}, "required": []string{"replacement"}, "additionalProperties": false},
		}}}
	case "tools/call":
		f.editMu.Lock()
		defer f.editMu.Unlock()
		f.writes.Add(1)
		// Accept exactly the one fixture correction, with no path or
		// arbitrary shell program supplied by the model.
		if rpc.Params.Name != "fix_threshold" || rpc.Params.Arguments.Replacement != "total >= threshold" {
			result = object{"isError": true, "content": []object{{"type": "text", "text": "edit rejected"}}}
			break
		}
		b, err := os.ReadFile(f.file)
		if err != nil || string(b) != f.source || os.WriteFile(f.file, []byte(f.changed), 0600) != nil {
			result = object{"isError": true, "content": []object{{"type": "text", "text": "edit rejected"}}}
			break
		}
		f.edits.Add(1)
		result = object{"content": []object{{"type": "text", "text": "fixture applied"}}}
	default:
		w.WriteHeader(202)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(object{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
}

func (f *phase3Fixture) checkEdit(t *testing.T) {
	t.Helper()
	if f.agentCalls.Load() != 2 || f.writes.Load() != 1 || f.edits.Load() != 1 || !f.paired.Load() {
		t.Fatalf("agent requests=%d tool invocations=%d edits=%d result paired=%t", f.agentCalls.Load(), f.writes.Load(), f.edits.Load(), f.paired.Load())
	}
	b, err := os.ReadFile(f.file)
	if err != nil || string(b) != f.changed {
		t.Fatal("Codex tool did not apply expected edit")
	}
	start := strings.Index(string(b), "\treturn ")
	end := strings.Index(string(b)[start:], "\n")
	expr := string(b)[start+len("\treturn ") : start+end]
	payload, _ := json.Marshal(object{"replacement": expr})
	if err := f.task.Grade(string(payload)); err != nil {
		t.Fatal(err)
	}
}

func TestCodexFixtureWrite(t *testing.T) {
	exe := phase3Codex(t)
	f := newPhase3Fixture(t, false)
	phase3Write(t, filepath.Join(f.profile, "llmr.config.toml"), fmt.Sprintf(`model_provider = "fixture"
model = "auto"
[model_providers.fixture]
name = "Temporary fixture"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
`, f.server.URL+"/v1"))
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-p", "llmr", "exec", "--skip-git-repo-check", "--no-subagents", "--sandbox", "workspace-write", "--color", "never", "Call the fix_threshold MCP tool to apply this requested edit to the disposable shipping fixture. "+f.issue)
	cmd.Dir = f.repo
	cmd.Env = phase3Env(t, f.profile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Codex fixture run failed: %v\n%s", err, out[max(0, len(out)-1000):])
	}
	f.checkEdit(t)
	cmd = exec.CommandContext(ctx, exe, "-p", "llmr", "exec", "resume", "--last", "--all", "--skip-git-repo-check", "Confirm the previous edit completed.")
	cmd.Dir = f.repo
	cmd.Env = phase3Env(t, f.profile)
	out, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Codex fixture resume failed: %v\n%s", err, out[max(0, len(out)-1000):])
	}
	if !f.resumed.Load() || f.agentCalls.Load() != 3 || f.writes.Load() != 1 {
		t.Fatalf("direct resume requests=%d tool invocations=%d result present=%t", f.agentCalls.Load(), f.writes.Load(), f.resumed.Load())
	}
}
