package codingtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/terminal"
)

const groupCodexStart = `{"type":"thread.started","thread_id":"test"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"0","type":"reasoning","text":"private interim text"}}
{"type":"item.completed","item":{"id":"1","type":"agent_message","phase":"commentary","text":"private interim text"}}
`
const groupClaudeStart = `{"type":"system","subtype":"init","tools":[],"mcp_servers":[],"plugins":[],"apiKeySource":"none","cwd":"private path"}
{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","isUsingOverage":false}}
{"type":"assistant","parent_tool_use_id":null,"message":{"role":"assistant","id":"a","content":[{"type":"thinking","thinking":"private interim text"}]}}
`

func groupFixture(name, msg string) string {
	body, _ := json.Marshal(msg)
	if name == "codex" {
		return groupCodexStart + fmt.Sprintf(`{"type":"item.completed","item":{"id":"2","type":"agent_message","phase":"final_answer","text":%s}}
{"type":"turn.completed","usage":{"input_tokens":24,"output_tokens":5}}`, body)
	}
	return groupClaudeStart + fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":null,"message":{"role":"assistant","id":"a","content":[{"type":"text","text":%s}]}}
{"type":"result","subtype":"success","is_error":false,"num_turns":1,"permission_denials":[],"stop_reason":"end_turn","result":%s,"duration_ms":600,"modelUsage":{}}`, body, body)
}

func groupParse(name, raw string) (string, error) {
	s := groupStream{name: name, stop: func() {}}
	for len(raw) > 0 {
		n := min(37, len(raw))
		s.Write([]byte(raw[:n]))
		raw = raw[n:]
	}
	return s.finish()
}

func TestGroupText(t *testing.T) {
	for _, name := range []string{"claude", "codex"} {
		for _, msg := range []string{"Try this.\n\n    indented\n\t**café** 🙂", strings.Repeat("🌱", 8000)} {
			for _, ending := range []string{"", "\n", "\r\n"} {
				got, err := groupParse(name, groupFixture(name, msg)+ending)
				if err != nil || got != msg {
					t.Fatalf("%s lost the final text: %v", name, err)
				}
			}
		}
		for _, bad := range []string{" ", "a\x00b", "\u202esecret", "api_key=veryprivatevalue", "sk-abcdefghijklmnopq", "Bearer abcdefghijklmnopq", strings.Repeat("🪴", 8001)} {
			if got, err := groupParse(name, groupFixture(name, bad)); got != "" || err == nil || strings.Contains(err.Error(), "privatevalue") {
				t.Errorf("%s accepted or echoed sensitive/malformed content", name)
			}
		}
		raw := groupFixture(name, "ok")
		for _, bad := range []string{strings.Replace(raw, "ok", "\xff", 1), raw + "\n{}", raw + raw, "not JSON", raw[:len(raw)-2]} {
			if got, err := groupParse(name, bad); got != "" || err == nil {
				t.Errorf("%s accepted malformed stream", name)
			}
		}
	}
}

func TestGroupCodexDisabledHostNotice(t *testing.T) {
	const start = `{"type":"turn.started"}`
	notice := fmt.Sprintf(`{"type":"item.completed","item":{"id":"item_0","type":"error","message":%q}}`, codeModeDisabledNotice)
	raw := groupFixture("codex", "answer")
	valid := strings.Replace(raw, start, notice+"\n"+start, 1)
	if got, err := groupParse("codex", valid); err != nil || got != "answer" {
		t.Fatalf("text reply after disabled-host notice: %q %v", got, err)
	}
	for _, bad := range []string{
		notice + "\n" + raw,
		strings.Replace(valid, start, notice+"\n"+start, 1),
		strings.Replace(raw, start, start+"\n"+notice, 1),
		strings.Replace(valid, codeModeDisabledNotice, codeModeDisabledNotice+" extra", 1),
		strings.Replace(valid, notice, strings.Replace(notice, "item.completed", "item.started", 1), 1),
		strings.Split(valid, start)[0],
	} {
		if got, err := groupParse("codex", bad); got != "" || err == nil {
			t.Error("accepted unexpected error, invalid order or incomplete reply")
		}
	}
}

func TestGroupClaudeBuiltins(t *testing.T) {
	const entry = `{"name":"cc-plugin-privacy","path":"builtin","source":"cc-plugin-privacy@builtin"}`
	reply := groupFixture("claude", "reply")
	with := func(plugins string) string {
		return strings.Replace(reply, `"plugins":[]`, `"plugins":[`+plugins+`]`, 1)
	}
	if got, err := groupParse("claude", with(entry)); err != nil || got != "reply" {
		t.Fatalf("safe-mode metadata: %q %v", got, err)
	}
	for _, raw := range []string{
		with(strings.Replace(entry, `"builtin"`, `"C:/plugin"`, 1)),
		with(strings.Replace(entry, "@builtin", "@marketplace", 1)),
		with(strings.Replace(entry, "privacy@", "flag@", 1)),
		with(strings.ReplaceAll(entry, "privacy", "unknown")),
		with(entry + "," + `{"name":"plugin","source":"plugin@custom","path":"builtin"}`),
		with(strings.Replace(entry, `"name":`, `"hook":"action","name":`, 1)),
		strings.Replace(with(entry), `"tools":[]`, `"tools":["Read"]`, 1),
		strings.Replace(with(entry), `"mcp_servers":[]`, `"mcp_servers":[{}]`, 1),
		strings.Replace(with(entry), `"type":"assistant"`, `"type":"hook_started"`, 1),
	} {
		if got, err := groupParse("claude", raw); err == nil || got != "" {
			t.Error("accepted unrecognized plugin or activity")
		}
	}
}

func TestGroupOnlyTextEvents(t *testing.T) {
	codex := groupFixture("codex", "ok")
	// Real startup failures arrive as error items before turn.started. Even a
	// valid-looking answer later in the stream must not hide such a failure.
	startup := `{"type":"item.completed","item":{"type":"error","message":"private startup failure"}}`
	if got, err := groupParse("codex", strings.Replace(codex, `{"type":"turn.started"}`, startup+"\n"+`{"type":"turn.started"}`, 1)); err == nil || got != "" || strings.Contains(err.Error(), "private") {
		t.Error("accepted or exposed a Codex startup error")
	}
	for _, typ := range []string{"command_execution", "mcp_tool_call", "file_change", "tool_call", "web_search", "new_unknown_event"} {
		raw := strings.Replace(codex, `"type":"reasoning"`, `"type":"`+typ+`"`, 1)
		if got, err := groupParse("codex", raw); err == nil || got != "" {
			t.Errorf("accepted Codex %s", typ)
		}
	}
	for _, bad := range []string{
		strings.Replace(codex, `"phase":"final_answer"`, `"phase":"commentary"`, 1),
		strings.Replace(codex, `"phase":"final_answer"`, `"phase":"commentary","phase":"final_answer"`, 1),
		strings.Replace(codex, `{"type":"turn.started"}`, "", 1),
	} {
		if _, err := groupParse("codex", bad); err == nil {
			t.Error("accepted incomplete or ambiguous Codex text")
		}
	}
	claude := groupFixture("claude", "ok")
	for _, tc := range [][2]string{
		{`"tools":[]`, `"tools":["Read"]`}, {`"plugins":[]`, `"plugins":[{}]`}, {`"mcp_servers":[]`, `"mcp_servers":[{}]`},
		{`"type":"thinking"`, `"type":"tool_use"`}, {`"type":"thinking"`, `"type":"server_tool_use"`},
		{`"type":"assistant"`, `"type":"user"`}, {`"parent_tool_use_id":null`, `"parent_tool_use_id":"agent"`},
		{`"subtype":"init"`, `"subtype":"hook_started"`}, {`"permission_denials":[]`, `"permission_denials":[{}]`},
		{`"num_turns":1`, `"num_turns":2`}, {`"stop_reason":"end_turn"`, `"stop_reason":"tool_use"`},
		{`"status":"allowed"`, `"status":"rejected"`}, {`"isUsingOverage":false`, `"isUsingOverage":true`},
		{`"result":"ok"`, `"result":"diagnostic"`}, {`"is_error":false`, `"is_error":true`},
		{`"apiKeySource":"none"`, `"apiKeySource":"user"`},
		{`"modelUsage":{}`, `"modelUsage":{"example":{"webSearchRequests":1}}`},
		{`"modelUsage":{}`, `"usage":{"server_tool_use":{"web_fetch_requests":1}}`},
	} {
		if got, err := groupParse("claude", strings.Replace(claude, tc[0], tc[1], 1)); got != "" || err == nil {
			t.Errorf("accepted Claude %s", tc[1])
		}
	}
}

func TestGroupChecksEveryLaunch(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows group launch")
	}
	p := pairFixture(t)
	ready := true
	var probes atomic.Int64
	orig := p.run
	p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
		probes.Add(1)
		if !ready && c.path == "codex" {
			return "Logged in using an API key - private-account", "", true
		}
		return orig(ctx, c, args, dir, env)
	}
	calls := 0
	run := func(ctx context.Context, cmd *exec.Cmd) error {
		calls++
		input, _ := io.ReadAll(cmd.Stdin)
		if !strings.HasSuffix(string(input), "private prompt") || strings.Contains(strings.Join(cmd.Args, " "), "private prompt") || cmd.Dir != p.project || !slices.Equal(cmd.Env, p.env) {
			t.Fatal("unsafe input, directory or environment")
		}
		args := strings.Join(cmd.Args, " ")
		var required []string
		switch cmd.Args[0] {
		case "claude":
			required = []string{"-p", "--safe-mode", "--restricted", "--tools  --", "--strict-mcp-config", "--permission-mode dontAsk", "--no-session-persistence", "--output-format stream-json"}
		case "codex":
			required = []string{"exec", "--sandbox read-only", "--no-subagents", "--disable shell_tool", "--disable unified_exec", "--disable plugins", "--ignore-user-config", "--ephemeral", `forced_login_method="chatgpt"`, `model_provider="openai"`, "--json -"}
			required = append(required, "-c features.skip_host_skill_discovery=true", "-c suppress_unstable_features_warning=true")
			required = append(required, "--disable code_mode --disable code_mode_only --disable code_mode_host")
		default:
			t.Fatal("unexpected executable")
		}
		for _, want := range required {
			if !strings.Contains(args, want) {
				t.Errorf("missing %s", want)
			}
		}
		io.WriteString(cmd.Stdout, groupFixture(cmd.Args[0], "ok"))
		io.WriteString(cmd.Stderr, "private diagnostic")
		return nil
	}
	alive := func() bool { return true }
	for _, name := range []string{"claude", "codex"} {
		got, err := p.groupReply(t.Context(), name, "private prompt", alive, run)
		if err != nil || got != "ok" {
			t.Fatal(name, err)
		}
	}
	ready = false
	got, err := p.groupReply(t.Context(), "claude", "private prompt", alive, run)
	if err == nil || got != "" || !strings.Contains(err.Error(), "API key") || strings.Contains(err.Error(), "private-account") || calls != 2 || probes.Load() != 6 {
		t.Fatal("stale credential status or leaked diagnostic")
	}
}

func TestGroupBlocksBeforeLaunch(t *testing.T) {
	p := pairFixture(t)
	noRun := func(context.Context, *exec.Cmd) error { t.Fatal("unexpected model launch"); return nil }
	alive := func() bool { return true }
	for _, bad := range []string{"", "password=privatevalue", "hi\x00", "\xff", strings.Repeat("x", 512<<10) + "x"} {
		if _, err := p.groupReply(t.Context(), "claude", bad, alive, noRun); err == nil {
			t.Error("accepted unsafe input")
		}
	}
	if _, err := p.groupReply(t.Context(), "untrusted", "ok", alive, noRun); err == nil {
		t.Error("unrecognized CLI")
	}
	if _, err := p.groupReply(t.Context(), "claude", "ok", func() bool { return false }, noRun); err == nil {
		t.Error("invalidated session")
	}
	p.run = func(context.Context, command, []string, string, []string) (string, string, bool) {
		t.Error("probed with unsafe settings")
		return "", "", false
	}
	if err := os.Mkdir(filepath.Join(p.home, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.home, ".claude", "settings.json"), []byte(`{"apiKeyHelper":"private-helper"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.groupReply(t.Context(), "codex", "ok", alive, noRun); err == nil || strings.Contains(err.Error(), "private-helper") {
		t.Fatal("unsafe settings")
	}
}

func TestGroupEnvironment(t *testing.T) {
	env := groupEnv(pairEnv([]string{"PATH=ok", "USERPROFILE=ok", "APPDATA=ok", "NoDefaultCurrentDirectoryInExePath=1", "OPENAI_API_KEY=private", "CLAUDE_CODE_OAUTH_TOKEN=private", "CODEX_HOME=private", "GH_TOKEN=private", "NODE_OPTIONS=private", "LLMR_ADMIN_TOKEN=private", "EXAMPLE_PASSWORD=private"}))
	if strings.Contains(strings.Join(env, " "), "private") || len(env) != 4 {
		t.Error("invalid account environment")
	}
}

func TestGroupPublicErrors(t *testing.T) {
	for _, name := range []string{"codex", "claude"} {
		for _, tc := range [][2]string{{"rate_limit_exceeded", "limit"}, {"unknown option", "Update"}, {"not logged in", "Sign in"}, {"permission denied", "permissions"}, {"uncategorized", "usable"}} {
			err := groupFailure(name, tc[0]+" private diagnostic")
			if !strings.Contains(err.Error(), tc[1]) || strings.Contains(err.Error(), "private") || !strings.Contains(strings.ToLower(err.Error()), name) {
				t.Error(err)
			}
		}
	}
}

func TestGroupCancellation(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows group launch")
	}
	p := pairFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var called bool
	al := func() bool { return true }
	run := func(child context.Context, cmd *exec.Cmd) error {
		called = true
		cmd.Path = os.Args[0]
		cmd.Args = []string{os.Args[0], "-test.run=^TestGroupSleepingCLI$"}
		cmd.Env = append(groupEnv(pairEnv(os.Environ())), "LLMR_GROUP_TEST_SLEEP=1")
		timer := time.AfterFunc(300*time.Millisecond, cancel)
		defer timer.Stop()
		return terminal.RunProgram(child, cmd)
	}
	start := time.Now()
	if got, err := p.groupReply(ctx, "codex", "ok", al, run); !called || got != "" || err == nil || ctx.Err() == nil || time.Since(start) > 8*time.Second {
		t.Fatal("running process did not stop with its context")
	}
	run = func(child context.Context, cmd *exec.Cmd) error {
		io.WriteString(cmd.Stdout, groupCodexStart+`{"type":"item.started","item":{"type":"command_execution"}}`+"\n")
		if !errors.Is(child.Err(), context.Canceled) {
			t.Fatal("tool action did not immediately cancel subprocess")
		}
		return child.Err()
	}
	if got, err := p.groupReply(t.Context(), "codex", "ok", al, run); got != "" || err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Fatal("accepted tool action")
	}
}

func TestGroupSleepingCLI(t *testing.T) {
	if os.Getenv("LLMR_GROUP_TEST_SLEEP") == "1" {
		time.Sleep(10 * time.Second)
	}
}

func TestGroupIsolatedDirectory(t *testing.T) {
	root, home, bin := t.TempDir(), t.TempDir(), t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, root)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "ProgramW6432", "ProgramFiles", "ProgramData"} {
		t.Setenv(key, home)
	}
	t.Setenv("PATH", bin)
	t.Setenv("EXAMPLE_PASSWORD", "private")
	for _, name := range []string{"claude", "codex", "node"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	first, cleanup, err := newGroup()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	second, cleanupSecond, err := newGroup()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupSecond()
	items, err := os.ReadDir(first.project)
	rootInfo, rootErr := os.Stat(root)
	parentInfo, parentErr := os.Stat(filepath.Dir(first.project))
	if rootErr != nil || parentErr != nil || !os.SameFile(rootInfo, parentInfo) {
		t.Fatal("scratch directory outside the selected temp folder")
	}
	if err != nil || len(items) != 0 || first.project == second.project || first.home != home || strings.Contains(strings.Join(first.env, " "), "EXAMPLE_PASSWORD") {
		t.Fatal("missing isolation between replies")
	}
	cleanup()
	if _, err := os.Stat(first.project); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("scratch directory survived cleanup")
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, done, err := newGroup(); err == nil {
		done()
		t.Fatal("accepted temp folder in Git project")
	}
}

func TestGroupScratchFileInvalidatesReply(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows group launch")
	}
	p := pairFixture(t)
	run := func(ctx context.Context, cmd *exec.Cmd) error {
		if err := os.WriteFile(filepath.Join(cmd.Dir, "artifact"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		io.WriteString(cmd.Stdout, groupFixture("claude", "ok"))
		return nil
	}
	if reply, err := p.groupReply(t.Context(), "claude", "ok", func() bool { return true }, run); reply != "" || err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Fatal("accepted unexpected filesystem activity")
	}
}
