package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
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

	"llmr.local/internal/command"
	"llmr.local/internal/gateway"
)

// A disposable native endpoint. The only executable tool in the CLI test
// is Claude Code's own Read, directed at a randomly generated project file.
type claudeFixture struct {
	url, path, needle    string
	hits, reads, returns atomic.Int32
}

func claudeEndpoint(t *testing.T) *claudeFixture {
	p := &claudeFixture{path: filepath.Join(t.TempDir(), "fixture.txt"), needle: fmt.Sprintf("orchid-%x", randomBytes(t, 8))}
	if err := os.WriteFile(p.path, []byte(p.needle), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model    string
			Stream   bool
			Tools    []struct{ Name string }
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "local-claude" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("Anthropic-Version") != "2023-06-01" || r.Header.Get("X-Claude-Code-Session-Id") != "" {
			t.Error("unexpected request metadata or leaked credential")
			w.WriteHeader(400)
			return
		}
		p.hits.Add(1)
		if r.URL.Path == "/v1/messages/count_tokens" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"input_tokens":42}`)
			return
		}
		if r.URL.Path != "/v1/messages" || !in.Stream || r.URL.RawQuery != "beta=true" {
			t.Error("expected streaming Messages and beta flag")
			w.WriteHeader(400)
			return
		}
		read, probe, returned := false, false, false
		for _, tool := range in.Tools {
			read = read || tool.Name == "Read"
			probe = probe || tool.Name == "llmr_check"
		}
		for _, msg := range in.Messages {
			if msg.Role == "user" && bytes.Contains(msg.Content, []byte(`"tool_result"`)) {
				returned = true
				if read {
					if !bytes.Contains(msg.Content, []byte(p.needle)) || !bytes.Contains(msg.Content, []byte("toolu_file")) {
						t.Error("missing real tool result or ID")
					}
					p.returns.Add(1)
				}
			}
		}
		if !probe && !read {
			t.Error("test expected an explicit tool")
			w.WriteHeader(400)
			return
		}
		name, id, args, answer := "llmr_check", "toolu_probe", map[string]string{}, "ready"
		if read {
			name, id, args, answer = "Read", "toolu_file", map[string]string{"file_path": p.path}, "verified-local-read"
			if !returned {
				p.reads.Add(1)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(kind string, fields map[string]any) {
			fields["type"] = kind
			b, _ := json.Marshal(fields)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
			w.(http.Flusher).Flush()
		}
		emit("message_start", map[string]any{"message": map[string]any{"id": "msg_example", "type": "message", "role": "assistant", "model": in.Model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]int{"input_tokens": 42, "output_tokens": 1}}})
		finish := "tool_use"
		if !returned {
			raw, _ := json.Marshal(args)
			emit("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "tool_use", "id": id, "name": name, "input": map[string]any{}}})
			emit("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "input_json_delta", "partial_json": string(raw)}})
		} else {
			finish = "end_turn"
			emit("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			emit("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": answer}})
		}
		emit("content_block_stop", map[string]any{"index": 0})
		emit("message_delta", map[string]any{"delta": map[string]any{"stop_reason": finish, "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 21}})
		emit("message_stop", map[string]any{})
	}))
	t.Cleanup(server.Close)
	p.url = server.URL + "/v1"
	return p
}

func randomBytes(t *testing.T, n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func addClaude(t *testing.T, p *claudeFixture) string {
	var m struct{ ID string }
	raw := cli(t, "add", "-url", p.url, "-model", "local-claude", "-label", "Local developer", "-protocol", "messages", "-input-rate", "1", "-output-rate", "2", "-output-limit", "4096", "-budget-usd", "1")
	if json.Unmarshal([]byte(raw), &m) != nil || m.ID == "" {
		t.Fatal("missing model ID")
	}
	return m.ID
}

func TestMessagesConformance(t *testing.T) {
	launch(t)
	p := claudeEndpoint(t)
	id := addClaude(t, p)
	cli(t, "conformance", "preview", "-id", id, "-json")
	var out bytes.Buffer
	if command.Run(t.Context(), []string{"conformance", "run", "-id", id, "-cap-usd", "0"}, &out) == nil || p.hits.Load() != 0 {
		t.Fatal("cap failed")
	}
	cli(t, "conformance", "run", "-id", id, "-cap-usd", "1", "-json")
	if p.hits.Load() != 3 {
		t.Fatal("unexpected request count", p.hits.Load())
	}
	cli(t, "pin", "-id", id)
	if !strings.Contains(cli(t, "preview"), "local-claude") || p.hits.Load() != 3 {
		t.Fatal("preview caused traffic")
	}
	cli(t, "test")
	if p.hits.Load() != 6 {
		t.Fatal("pinned Messages check did not complete")
	}
}

func TestInstalledClaudeCode(t *testing.T) {
	if os.Getenv("LLMR_CLAUDE_SMOKE") != "1" {
		t.Skip("set LLMR_CLAUDE_SMOKE=1 with Claude Code installed")
	}
	_, dir := launch(t)
	p := claudeEndpoint(t)
	t.Chdir(filepath.Dir(p.path))
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "must-not-be-used")
	t.Setenv("ANTHROPIC_API_KEY", "must-not-be-used")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	separate := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", separate)
	id := addClaude(t, p)
	cli(t, "verify", "-id", id)
	cli(t, "claude", "connect", "-id", id)
	cli(t, "claude", "connect", "-id", id, "-apply")
	if p.hits.Load() != 3 || !strings.Contains(cli(t, "preview"), "Simulated") {
		t.Fatal("unexpected connection traffic or pin change")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	var result bytes.Buffer
	const session = "13ef3971-a187-459f-92d3-e0038aa5eca8"
	err := command.Run(ctx, []string{"claude", "run", "--", "--session-id", session, "-p", "Read fixture.txt with Read and report the result.", "--tools", "Read", "--allowedTools", "Read", "--max-turns", "3"}, &result)
	if err != nil || !strings.Contains(result.String(), "verified-local-read") || p.reads.Load() != 1 || p.returns.Load() != 1 {
		t.Fatalf("Claude tool exchange failed: %v, hits %d, reads %d, returns %d, output %.350s", err, p.hits.Load(), p.reads.Load(), p.returns.Load(), result.String())
	}
	result.Reset()
	err = command.Run(ctx, []string{"claude", "run", "--", "--resume", session, "-p", "Confirm the previous result without reading the file again.", "--tools", "Read", "--allowedTools", "Read", "--max-turns", "2"}, &result)
	if err != nil || !strings.Contains(result.String(), "verified-local-read") || p.reads.Load() != 1 || p.returns.Load() != 2 {
		t.Fatalf("resume failed: %v, requests %d, reads %d, results %d, output %.320s", err, p.hits.Load(), p.reads.Load(), p.returns.Load(), result.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "claude")); err != nil {
		t.Fatal("missing isolated profile")
	}
	if files, err := os.ReadDir(separate); err != nil || len(files) != 0 {
		t.Fatal("original Claude home changed")
	}
	raw := cli(t, "receipts")
	if strings.Contains(raw, p.needle) || strings.Contains(raw, p.path) || !strings.Contains(raw, "toolu_file") {
		t.Fatal("receipt privacy or missing invocation")
	}
	cli(t, "claude", "disconnect")
	var s gateway.State
	if json.Unmarshal([]byte(cli(t, "status")), &s) != nil || s.Claude.Connected || s.Pinned != "demo" {
		t.Fatal("disconnect failed")
	}
	t.Log("Claude Code read the temporary file and returned its contents under the matching tool ID. The application pin and original Claude home were unchanged.")
}

func TestClaudeDashboard(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("Claude Code unavailable")
	}
	_, dir := launch(t)
	p := claudeEndpoint(t)
	cmd := exec.CommandContext(t.Context(), "node", "claude.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_MESSAGES="+p.url)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if p.hits.Load() != 6 {
		t.Fatal("expected exactly two count + two-turn checks", p.hits.Load())
	}
	t.Log(string(out))
}
