package codingtools

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const projectClaudeSuccess = `{"type":"result","result":"Success","subtype":"success","is_error":false,"permission_denials":[]}`

func TestProjectReport(t *testing.T) {
	inject := func(kind string) string {
		marker := `{"type":"turn.started"}`
		return strings.Replace(groupFixture("codex", "Success"), marker, marker+"\n"+`{"type":"item.completed","item":{"type":"`+kind+`","text":"local output"}}`, 1)
	}
	call := func(fields string) string {
		return strings.Replace(inject("tool_call"), `"text":"local output"`, fields, 1)
	}
	cases := []struct {
		tool, data string
		edit, pass bool
	}{
		{"codex", inject("command_execution"), false, true},
		{"codex", call(`"tool":"exec"`), false, true},
		{"codex", call(`"tool":"wait"`), false, true},
		{"codex", call(`"tool":"exec","namespace":"connected"`), false, false},
		{"codex", call(`"tool":"exec_command"`), false, true},
		{"codex", call(`"tool":"shell_command"`), false, true},
		{"codex", call(`"tool":"apply_patch"`), true, true},
		{"codex", call(`"tool":"apply_patch"`), false, false},
		{"codex", call(`"tool":"mcp__search"`), true, false},
		{"codex", call(`"tool":"exec_command","namespace":"external"`), true, false},
		{"codex", call(`"tool":"web_search"`), false, false},
		{"codex", inject("tool_call"), false, false},
		{"codex", inject("file_change"), false, false},
		{"codex", inject("file_change"), true, true},
		{"codex", inject("web_search"), true, false},
		{"codex", inject("mcp_tool_call"), true, false},
		{"codex", inject("unknown"), false, false},
		{"codex", groupCodexStart, false, false},
		{"codex", groupFixture("codex", "Success") + "\n{}", false, false},
		{"codex", groupFixture("codex", "\x00"), false, false},
		{"claude", projectClaudeSuccess, false, true},
	}
	for _, extra := range []string{`"RESULT":"Success"`, `"permission_denials":[{}]`, `"apiKeySource":"env"`, `"rate_limit_info":{"isUsingOverage":true}`, `"usage":{"server_tool_use":{"web_search_requests":1}}`, `"modelUsage":{"test":{"webSearchRequests":1}}`, `"mcp_servers":[{}]`} {
		data := strings.Replace(projectClaudeSuccess, `"permission_denials":[]`, extra, 1)
		if out, err := projectReport("claude", []byte(data), false); err == nil || out != "" {
			t.Errorf("accepted %s", extra)
		}
	}
	for i, tc := range cases {
		out, err := projectReport(tc.tool, []byte(tc.data), tc.edit)
		if tc.pass && (out != "Success" || err != nil) || !tc.pass && (err == nil || out != "") {
			t.Errorf("case %d: %q %v", i, out, err)
		}
	}
}

func TestCodeModeProjectHandoff(t *testing.T) {
	prefix := groupCodexStart + `{"type":"item.started","item":{"type":"tool_call","tool":"exec","id":"one"}}
`
	end := `{"type":"item.completed","item":{"type":"tool_call","tool":"exec","id":"one","text":"private local text"}}
{"type":"item.started","item":{"type":"tool_call","tool":"wait","id":"two"}}
{"type":"item.completed","item":{"type":"tool_call","tool":"wait","id":"two"}}
` + strings.TrimPrefix(groupFixture("codex", "Final only"), groupCodexStart)
	for _, tc := range []struct{ item, reason string }{
		{`"type":"command_execution","aggregated_output":"private"`, ""},
		{`"type":"tool_call","tool":"exec_command"`, ""},
		{`"type":"tool_call","tool":"new_reader"`, "unrecognized_tool"},
		{`"type":"tool_call","tool":"exec","namespace":"remote"`, "namespaced_tool"},
		{`"type":"tool_call","tool":"apply_patch"`, "write_in_read_only"},
		{`"type":"file_change"`, "write_in_read_only"},
		{`"type":"web_search"`, "external_tool"},
		{`"type":"mcp_tool_call","tool":"mcp__private__search"`, "external_tool"},
		{`"type":"collab_tool_call"`, "external_tool"},
		{`"type":"tool_call","tool":"sk_PRIVATE_credential","namespace":"https://private.example/path"`, "namespaced_tool"},
		{`"type":"tool_call","tool":"token_secret"`, "unrecognized_tool"},
		{`"type":"tool_call","tool":"<img src=private>"`, "unrecognized_tool"},
		{`"type":"tool_call","tool":"exec","tool":"wait"`, "invalid_event"},
	} {
		raw := prefix + `{"type":"item.completed","item":{` + tc.item + `,"arguments":"private","command":"private"}}` + "\n" + end
		out, err := projectReport("codex", []byte(raw), false)
		if tc.reason == "" {
			if err != nil || out != "Final only" || ProjectDiagnostic(err) != "" {
				t.Fatalf("unexpected result %q %v", out, err)
			}
			continue
		}
		info := ProjectDiagnostic(err)
		if err == nil || out != "" || !strings.Contains(info, tc.reason) || len(info) > 400 || strings.ContainsAny(info, "<>/:") || strings.Contains(strings.ToLower(info+err.Error()), "private") || strings.Contains(info, "token_secret") {
			t.Errorf("bad failure for %q: %v (%s)", tc.item, err, info)
		}
		if strings.Contains(tc.item, "new_reader") && !strings.Contains(info, "Tool new_reader · Namespace (none)") {
			t.Error(info)
		}
		if tc.reason == "namespaced_tool" && strings.Contains(tc.item, "remote") && !strings.Contains(info, "Tool exec · Namespace remote") {
			t.Error(info)
		}
	}
	if out, err := projectReport("codex", []byte(prefix+`{"type":"turn.completed"}`), false); err == nil || out != "" {
		t.Fatal("accepted missing final report")
	}
}

func TestProjectConnectorBoundary(t *testing.T) {
	p := pairFixture(t)
	base := p.project
	p.project = filepath.Join(base, "repo", "sub")
	if err := os.MkdirAll(p.project, 0700); err != nil {
		t.Fatal(err)
	}
	addServer := func(dir string) {
		sub := filepath.Join(dir, ".codex")
		if err := os.MkdirAll(sub, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "config.toml"), []byte("[mcp_servers.other]\ncommand='test'\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	addServer(base)
	if _, _, err := p.projectCommand("codex", false); err == nil {
		t.Fatal("parent MCP allowed")
	}
	if err := os.Mkdir(filepath.Join(base, "repo", ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.projectCommand("codex", false); err != nil {
		t.Fatal(err)
	}
	addServer(filepath.Join(base, "repo"))
	if _, _, err := p.projectCommand("codex", false); err == nil {
		t.Fatal("repository MCP allowed")
	}
	if err := p.agentSetup(false); err == nil {
		t.Fatal("project-only review missed second participant's MCP settings")
	}
	if err := p.agentSetup(true); err != nil {
		t.Fatal(err)
	}
	p.claude.prefix = []string{"wrapper.js"}
	if err := p.agentSetup(true); err == nil {
		t.Fatal("interactive wrapper passed review")
	}
	p.claude.path = ""
	if err := p.agentSetup(false); err == nil || !strings.Contains(err.Error(), "Install") {
		t.Fatal("missing participant passed review")
	}
}

func TestProjectTurnExecution(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows project launch")
	}
	for _, tool := range []string{"claude", "codex"} {
		for _, scenario := range []string{"read", "edit", "signout", "limit", "stale"} {
			t.Run(tool+"/"+scenario, func(t *testing.T) {
				p := pairFixture(t)
				if err := os.Mkdir(filepath.Join(p.project, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
				p.env = append(p.env, "LLMR_GATEWAY=private", "APP_SECRET=private")
				started := false
				edit := scenario == "edit"
				valid := func() bool { return scenario != "stale" }
				runner := func(ctx context.Context, cmd *exec.Cmd, ready func()) error {
					args := strings.Join(cmd.Args, " ")
					data, _ := io.ReadAll(cmd.Stdin)
					if cmd.Dir != p.project || string(data) != "Investigate this.\n" || strings.Contains(args, "Investigate") || strings.Contains(strings.Join(cmd.Env, " "), "private") {
						t.Fatal("project or input isolation failed")
					}
					required := []string{"--strict-mcp-config", "--safe-mode", "--restricted", "disableAllHooks", "Read,Glob,Grep", "dontAsk"}
					if tool == "codex" {
						required = []string{"--ignore-user-config", "--enable code_mode_host", "--disable plugins", "--disable apps", "--disable hooks", "mcp_servers={}", "--no-subagents", `forced_login_method="chatgpt"`, `web_search="disabled"`, "--sandbox read-only"}
						if strings.Contains(args, "--disable code_mode") {
							t.Fatal("model tool format overridden")
						}
						if edit {
							required[len(required)-1] = "--sandbox workspace-write"
						}
					} else if strings.Contains(args, "Write") != edit || strings.Contains(args, "Bash") {
						t.Fatal("excess tools")
					}
					for _, want := range required {
						if !strings.Contains(args, want) {
							t.Fatalf("missing %s", want)
						}
					}
					ready()
					if scenario == "limit" {
						data := `{"type":"result","subtype":"error","is_error":true,"result":"usage limit private"}`
						if tool == "codex" {
							data = `{"type":"error","message":"usage limit private"}`
						}
						io.WriteString(cmd.Stdout, data)
						return errors.New("private")
					}
					if scenario == "signout" {
						p.run = func(context.Context, command, []string, string, []string) (string, string, bool) {
							return "", "", false
						}
					}
					dataOut := projectClaudeSuccess
					if tool == "codex" {
						dataOut = groupFixture(tool, "Success")
					}
					_, err := io.WriteString(cmd.Stdout, dataOut)
					return err
				}
				out, err := p.projectTurn(t.Context(), tool, "Investigate this.", edit, valid, func() { started = true }, runner)
				if started != (scenario != "stale") {
					t.Fatal("wrong readiness")
				}
				if edit || scenario == "read" {
					if err != nil || out != "Success" {
						t.Fatalf("%q %v", out, err)
					}
				} else if err == nil || out != "" || strings.Contains(err.Error(), "private") || scenario == "limit" && !strings.Contains(err.Error(), "usage limit") {
					t.Fatalf("unsafe result %q %v", out, err)
				}
			})
		}
	}
}
