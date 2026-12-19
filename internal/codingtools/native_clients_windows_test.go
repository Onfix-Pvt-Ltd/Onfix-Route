//go:build windows

package codingtools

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
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/agentbridge"
)

// Exercise the real MCP clients offline. Only this opt-in test provides a
// synthetic provider, a disposable profile and permission for the two fixture
// tools. The providers refuse to submit before receiving the previous report.
func TestInstalledNativeHandoffs(t *testing.T) {
	if os.Getenv("LLMR_CODEX_SMOKE") != "1" || os.Getenv("LLMR_CLAUDE_SMOKE") != "1" {
		t.Skip("opt in to both installed CLIs against loopback")
	}
	codex, err := exec.LookPath("codex.exe")
	if err != nil {
		t.Fatal(err)
	}
	claude, err := exec.LookPath("claude.exe")
	if err != nil {
		t.Fatal(err)
	}
	task := "Schedule " + rand.Text()[:8]
	proposal := exerciseInstalledCodex(t, codex, task, "Proposal "+rand.Text()[:8], false)
	critique := exerciseInstalledClaude(t, claude, task+" "+proposal, "Critique "+rand.Text()[:8])
	final := exerciseInstalledCodex(t, codex, task+" "+proposal+" "+critique, "Decision "+proposal+" "+critique, false)
	if final != "Decision "+proposal+" "+critique {
		t.Fatal("missing handoff")
	}
}

func exerciseInstalledClaude(t *testing.T, cli, sample, answer string) string {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	home, repo := t.TempDir(), t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	turn, err := agentbridge.New(ctx, sample)
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Close()
	boot, err := turn.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close()
	type obj = map[string]any
	const pickup = "mcp__llmr_turn__get_task"
	const submit = "mcp__llmr_turn__submit_result"
	config, _ := json.Marshal(obj{"mcpServers": obj{"llmr_turn": obj{"type": "stdio", "command": exe, "args": []string{"-test.run=^TestNativeBridgeChild$", "--", "--test-bridge", boot.Name()}, "alwaysLoad": true}}})
	var requests atomic.Int32
	var received atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages/count_tokens" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"input_tokens":20}`)
			return
		}
		if r.URL.Path != "/v1/messages" || r.Method != "POST" || r.Header.Get("X-Api-Key") != "fixture-only" {
			w.WriteHeader(400)
			return
		}
		var req struct {
			Model    string
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		n := requests.Add(1)
		for _, m := range req.Messages {
			if m.Role == "user" && bytes.Contains(m.Content, []byte("tool_result")) && bytes.Contains(m.Content, []byte(sample)) {
				received.Store(true)
			}
		}
		if n > 3 || n == 2 && !received.Load() {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(kind string, o obj) {
			o["type"] = kind
			data, _ := json.Marshal(o)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
			w.(http.Flusher).Flush()
		}
		emit("message_start", obj{"message": obj{"id": fmt.Sprintf("msg_test_%d", n), "type": "message", "role": "assistant", "model": req.Model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": obj{"input_tokens": 40, "output_tokens": 1}}})
		finish := "tool_use"
		if n < 3 {
			name, params := pickup, obj{}
			if n == 2 {
				name = submit
				params["summary"] = answer
			}
			raw, _ := json.Marshal(params)
			emit("content_block_start", obj{"index": 0, "content_block": obj{"type": "tool_use", "id": fmt.Sprintf("toolu_test_%d", n), "name": name, "input": obj{}}})
			emit("content_block_delta", obj{"index": 0, "delta": obj{"type": "input_json_delta", "partial_json": string(raw)}})
		} else {
			finish = "end_turn"
			emit("content_block_start", obj{"index": 0, "content_block": obj{"type": "text", "text": ""}})
			emit("content_block_delta", obj{"index": 0, "delta": obj{"type": "text_delta", "text": "Report delivered"}})
		}
		emit("content_block_stop", obj{"index": 0})
		emit("message_delta", obj{"delta": obj{"stop_reason": finish, "stop_sequence": nil}, "usage": obj{"output_tokens": 21}})
		emit("message_stop", obj{})
	}))
	defer provider.Close()
	cmd := exec.CommandContext(ctx, cli, "-p", "--bare", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--permission-mode", "dontAsk", "--settings", `{"disableAllHooks":true}`, "--mcp-config", string(config), "--tools", "", "--allowedTools", pickup+","+submit, "--max-turns", "4", "--output-format", "json", "--", turnPrompt)
	cmd.Dir = repo
	for _, k := range []string{"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "PATHEXT", "COMSPEC", "SystemDrive"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "USERPROFILE="+home, "LOCALAPPDATA="+home, "APPDATA="+home, "CLAUDE_CONFIG_DIR="+home, "ANTHROPIC_BASE_URL="+provider.URL, "ANTHROPIC_API_KEY=fixture-only", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", "NO_PROXY=127.0.0.1", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "ALL_PROXY=http://127.0.0.1:1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	boot.SetParent(uint32(cmd.Process.Pid))
	err = cmd.Wait()
	select {
	case report := <-turn.Result():
		if received.Load() && report == answer && err == nil {
			return report
		}
	default:
	}
	t.Fatalf("Claude fixture exit %v, local requests %d, pickup %t", err, requests.Load(), received.Load())
	return ""
}
