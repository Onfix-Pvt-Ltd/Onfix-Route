//go:build windows

package codingtools

import (
	"bytes"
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

	"llmr.local/internal/agentbridge"
)

// This process takes the place of the "agent-bridge" subcommand when
// Codex starts the temporary MCP server. Match the parent's image.
func TestNativeBridgeChild(t *testing.T) {
	if len(os.Args) < 4 || os.Args[len(os.Args)-2] != "--test-bridge" {
		return
	}
	if agentbridge.ServeChild(t.Context(), os.Args[len(os.Args)-1], os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// Use the installed Codex JSON event producer with a scripted local provider.
// No user home, API key, subscription login or provider network is needed.
func TestProjectCodexEvents(t *testing.T) {
	if os.Getenv("LLMR_CODEX_SMOKE") != "1" {
		t.Skip("set LLMR_CODEX_SMOKE=1 for the installed CLI against loopback")
	}
	cli, err := exec.LookPath("codex.exe")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("project", func(t *testing.T) { exerciseInstalledCodex(t, cli, "Synthetic schedule", "", false) })
	t.Run("codeModeOnly", func(t *testing.T) { exerciseInstalledCodex(t, cli, "Synthetic schedule", "", true) })
	t.Run("bridge", func(t *testing.T) { exerciseInstalledCodex(t, cli, "Synthetic schedule", "Local handoff", false) })
}

func exerciseInstalledCodex(t *testing.T, cli, sample, answer string, codeMode bool) string {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	bridge := answer != ""
	count := int32(2)
	if bridge {
		count = 3
	}
	home, repo := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if !bridge {
		if err := os.WriteFile(filepath.Join(repo, "schedule.txt"), []byte(sample), 0600); err != nil {
			t.Fatal(err)
		}
	}
	type obj = map[string]any
	var calls atomic.Int32
	var read atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Method != "POST" {
			w.WriteHeader(404)
			return
		}
		var req struct {
			Tools []struct{ Name, Type string }
			Input []struct {
				Type   string
				Output json.RawMessage
			}
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		n := calls.Add(1)
		for _, entry := range req.Input {
			if (entry.Type == "function_call_output" || entry.Type == "custom_tool_call_output") && bytes.Contains(entry.Output, []byte(sample)) {
				read.Store(true)
			}
		}
		if n > count {
			w.WriteHeader(400)
			return
		}
		item := obj{"id": "msg_done", "type": "message", "role": "assistant", "phase": "final_answer", "content": []obj{{"type": "output_text", "text": "Local report"}}, "status": "completed"}
		if bridge && n < count {
			tool, args := "get_task", "{}"
			if n == 2 {
				if !read.Load() {
					w.WriteHeader(400)
					return
				}
				payload, _ := json.Marshal(obj{"summary": answer})
				tool, args = "submit_result", string(payload)
			}
			item = obj{"id": fmt.Sprintf("fc_%d", n), "type": "function_call", "name": tool, "namespace": "mcp__llmr_turn", "call_id": fmt.Sprintf("call_%d", n), "arguments": args, "status": "completed"}
			for _, known := range req.Tools {
				if known.Name == "mcp__llmr_turn__"+tool {
					delete(item, "namespace")
					item["name"] = known.Name
				}
			}
		} else if n == 1 && codeMode {
			var execTool, waitTool bool
			for _, spec := range req.Tools {
				execTool = execTool || spec.Name == "exec" && spec.Type == "custom"
				waitTool = waitTool || spec.Name == "wait" && spec.Type == "function"
			}
			if !execTool || !waitTool {
				t.Error("model requires Code Mode but CLI did not expose exec and wait")
				w.WriteHeader(400)
				return
			}
			item = obj{"id": "ct_1", "type": "custom_tool_call", "name": "exec", "call_id": "call_1",
				"input": `const r=await tools.exec_command({cmd:"Get-Content -LiteralPath schedule.txt"});text(r.output)`, "status": "completed"}
		} else if n == 1 {
			tool, args := "exec_command", `{"cmd":"Get-Content -LiteralPath schedule.txt"}`
			for _, t := range req.Tools {
				if t.Name == "shell_command" {
					tool, args = t.Name, `{"command":"Get-Content -LiteralPath schedule.txt"}`
				}
			}
			item = obj{"id": "fc_1", "type": "function_call", "name": tool, "call_id": "call_1", "arguments": args, "status": "completed"}
		}
		id := fmt.Sprintf("resp_fixture_%d", n)
		w.Header().Set("Content-Type", "text/event-stream")
		seq := 0
		event := func(kind string, o obj) {
			o["type"] = kind
			o["sequence_number"] = seq
			seq++
			data, _ := json.Marshal(o)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
			w.(http.Flusher).Flush()
		}
		event("response.created", obj{"response": obj{"id": id, "status": "in_progress", "object": "response", "output": []obj{}}})
		event("response.output_item.done", obj{"item": item, "output_index": 0})
		event("response.completed", obj{"response": obj{"id": id, "object": "response", "output": []obj{item}, "status": "completed", "usage": obj{"input_tokens": 42, "output_tokens": 8, "total_tokens": 50}}})
	}))
	defer provider.Close()
	p := pairSession{project: repo, home: home}
	_, args, err := p.projectCommand("codex", false)
	if err != nil {
		t.Fatal(err)
	}
	// Replace only the account and provider settings in the disposable test.
	for i, v := range args {
		switch v {
		case `forced_login_method="chatgpt"`:
			args[i] = `check_for_update_on_startup=false`
		case `model_provider="openai"`:
			args[i] = `model_provider="fixture"`
		}
	}
	args = append(args[:len(args)-1], "-c", `analytics.enabled=false`, "-c", `model="gpt-5.1-codex"`, "-c", `model_providers.fixture={name="Loopback",base_url="`+provider.URL+`/v1",wire_api="responses",requires_openai_auth=false,request_max_retries=0,stream_max_retries=0}`, "-")
	args = append(args[:len(args)-1], "-c", `windows.sandbox="unelevated"`, "-")
	if codeMode {
		// The default fixture uses fallback metadata. Supply a separate model
		// catalog so this exercises the host selection made in production.
		meta := obj{"slug": "gpt-5.1-codex", "display_name": "Fixture", "description": "Offline test",
			"default_reasoning_level": "medium", "supported_reasoning_levels": []string{}, "shell_type": "unified_exec",
			"visibility": "list", "supported_in_api": true, "priority": 1, "base_instructions": "Local test only.",
			"default_reasoning_summary": "none", "support_verbosity": true, "apply_patch_tool_type": "freeform",
			"truncation_policy": obj{"mode": "tokens", "limit": 10000}, "supports_parallel_tool_calls": true,
			"context_window": 100000, "experimental_supported_tools": []string{}, "tool_mode": "code_mode_only"}
		data, err := json.Marshal(obj{"models": []obj{meta}})
		if err != nil {
			t.Fatal(err)
		}
		catalog := filepath.Join(home, "catalog.json")
		if err := os.WriteFile(catalog, data, 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args[:len(args)-1], "-c", fmt.Sprintf("model_catalog_json=%q", catalog), "-")
	}
	var boot *agentbridge.Bootstrap
	var turn *agentbridge.Bridge
	if bridge {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		turn, err = agentbridge.New(ctx, sample)
		if err != nil {
			t.Fatal(err)
		}
		defer turn.Close()
		boot, err = turn.Bootstrap(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer boot.Close()
		path, _ := json.Marshal(exe)
		params, _ := json.Marshal([]string{"-test.run=^TestNativeBridgeChild$", "--", "--test-bridge", boot.Name()})
		// Scope test permission to our own local fixture. Interactive
		// production sessions keep on-request approvals.
		mcp := `mcp_servers.llmr_turn={command=` + string(path) + `,args=` + string(params) + `,enabled=true,required=true,default_tools_approval_mode="approve"}`
		args = append(args[:len(args)-1], "-c", mcp, "-")
		args = append([]string{"--no-daemon"}, args...)
	}
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Dir = repo
	for _, k := range []string{"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "PATHEXT", "COMSPEC", "SystemDrive"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home, "HOME="+home, "USERPROFILE="+home, "NO_PROXY=127.0.0.1", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "ALL_PROXY=http://127.0.0.1:1")
	cmd.Stdin = strings.NewReader("Read only schedule.txt and report.\n")
	if bridge {
		cmd.Stdin = strings.NewReader(turnPrompt + "\n")
	}
	var events bytes.Buffer
	cmd.Stdout = &events
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if bridge {
		boot.SetParent(uint32(cmd.Process.Pid))
	}
	err = cmd.Wait()
	if bridge {
		select {
		case result := <-turn.Result():
			if result != answer || !read.Load() || err != nil || calls.Load() != count {
				t.Fatalf("CLI %v, calls %d, pickup %t", err, calls.Load(), read.Load())
			}
			return result
		default:
			t.Fatalf("no MCP report, CLI %v, calls %d, pickup %t", err, calls.Load(), read.Load())
		}
		return ""
	}
	report, parseErr := projectReport("codex", events.Bytes(), false)
	if err != nil || calls.Load() != count || !read.Load() || parseErr != nil || report != "Local report" {
		t.Fatalf("CLI %v, calls %d, local read %t, report %v", err, calls.Load(), read.Load(), parseErr)
	}
	return report
}
