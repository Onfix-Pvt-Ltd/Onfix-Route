// Offline CLI fixture for the Windows subscription group chat browser test.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type message struct {
	Author, Text, Phase string
}

type discussionData struct {
	History, Current []message
	CodexRole        string `json:"codex_role"`
	ClaudeRole       string `json:"claude_role"`
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func fail(reason string) {
	fmt.Fprintln(os.Stderr, reason)
	os.Exit(2)
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		fail("fixture executable unavailable")
	}
	name := strings.TrimSuffix(filepath.Base(exe), ".exe")
	bin := filepath.Dir(exe)
	args := os.Args[1:]
	switch name + " " + strings.Join(args, " ") {
	case "claude auth status --json":
		switch {
		case exists(filepath.Join(bin, "signed-out")):
			fmt.Print(`{"loggedIn":false}`)
		case exists(filepath.Join(bin, "api-key")):
			fmt.Print(`{"authMethod":"api_key","loggedIn":true,"apiKeySource":"user"}`)
		default:
			fmt.Print(`{"authMethod":"claude.ai","loggedIn":true,"subscriptionType":"pro"}`)
		}
		return
	case "codex login status":
		if exists(filepath.Join(bin, "signed-out")) {
			fmt.Fprintln(os.Stderr, "Not logged in")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "Logged in using ChatGPT")
		return
	}

	checkInvocation(name, args)
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 513<<10))
	const delimiter = "Discussion data follows in JSON. The last user request is the first message in current.\n"
	before, after, ok := strings.Cut(string(raw), delimiter)
	var data discussionData
	if err != nil || !ok || !strings.Contains(before, "You are "+name+",") || !strings.Contains(before, "Do not invoke tools") ||
		json.Unmarshal([]byte(after), &data) != nil || len(data.Current) == 0 || data.Current[0].Author != "user" {
		fail("fixture invalid prompt")
	}
	_, phaseAndRest, ok := strings.Cut(before, "Current phase: ")
	phase, _, hasEnd := strings.Cut(phaseAndRest, ".")
	if !ok || !hasEnd || (phase == "independent" && len(data.Current) != 1) {
		fail("fixture invalid phase or independence")
	}
	request := data.Current[0].Text
	if strings.Contains(request, "Hold this turn") {
		time.Sleep(time.Minute)
		return
	}
	if strings.Contains(request, "Trigger plan limit") {
		fail("subscription usage limit reached")
	}
	if strings.Contains(request, "Change billing during discussion") {
		if phase != "open" {
			fail("another model started after a billing change")
		}
		if err := os.WriteFile(filepath.Join(bin, "api-key"), []byte("fixture"), 0600); err != nil {
			fail("fixture cannot change billing")
		}
	}
	reply := response(name, phase, request, data)
	writeReply(name, reply)
}

func checkInvocation(name string, args []string) {
	dir, err := os.Getwd()
	entries, readErr := os.ReadDir(dir)
	if err != nil || readErr != nil || len(entries) != 0 || !strings.HasPrefix(filepath.Base(dir), "llmr-group-") {
		fail("fixture group workspace is not isolated")
	}
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "AWS_ACCESS_KEY_ID", "LLMR_HOME", "LLMR_TEST_SECRET"} {
		if _, exists := os.LookupEnv(key); exists {
			fail("fixture inherited an unsafe environment variable")
		}
	}
	has := func(flag, value string) bool {
		for i := range args[:max(0, len(args)-1)] {
			if args[i] == flag && args[i+1] == value {
				return true
			}
		}
		return false
	}
	switch name {
	case "codex":
		if len(args) == 0 || args[0] != "exec" || args[len(args)-1] != "-" || !has("--sandbox", "read-only") ||
			!has("-c", `forced_login_method="chatgpt"`) || !has("-c", `model_provider="openai"`) ||
			!has("-c", `approval_policy="never"`) || !has("-c", `web_search="disabled"`) ||
			!has("-c", "features.skip_host_skill_discovery=true") || !has("-c", "suppress_unstable_features_warning=true") ||
			!has("-c", "sandbox_workspace_write.network_access=false") || !has("-c", "project_doc_max_bytes=0") {
			fail("fixture unsafe Codex arguments")
		}
		for _, arg := range []string{"--json", "--ephemeral", "--ignore-user-config", "--no-subagents", "--strict-config", "--ignore-rules"} {
			if !slices.Contains(args, arg) {
				fail("fixture missing required Codex option")
			}
		}
		for _, feature := range []string{"shell_tool", "unified_exec", "code_mode", "code_mode_only", "code_mode_host", "plugins", "hooks", "apps", "multi_agent_v2", "memories", "image_generation"} {
			if !has("--disable", feature) {
				fail("fixture active Codex tool")
			}
		}
	case "claude":
		if len(args) == 0 || args[0] != "-p" || !has("--tools", "") || !has("--permission-mode", "dontAsk") ||
			!has("--output-format", "stream-json") || !has("--settings", `{"disableAllHooks":true}`) {
			fail("fixture unsafe Claude arguments")
		}
		for _, arg := range []string{"--restricted", "--safe-mode", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--verbose", "--include-hook-events"} {
			if !slices.Contains(args, arg) {
				fail("fixture missing required Claude option")
			}
		}
	default:
		fail("fixture unknown assistant")
	}
}

func response(name, phase, request string, data discussionData) string {
	if strings.Contains(request, "How can SmartServe") {
		switch phase {
		case "open":
			return "Add a unique index for each table and time slot. Acquire a short hold at checkout, then process payment outside the transaction."
		case "critique":
			if len(data.Current) != 2 || data.Current[1].Author != "codex" || !strings.Contains(data.Current[1].Text, "unique index") {
				fail("fixture missing the opening proposal")
			}
			return "A unique start time still allows overlapping bookings. Reserve every occupied slot and release expired holds explicitly."
		case "conclude":
			if len(data.Current) != 3 || data.Current[2].Author != "claude" || !strings.Contains(data.Current[2].Text, "overlapping bookings") {
				fail("fixture missing the critique")
			}
			return "Use one expiring hold across all occupied slots. This covers Claude’s overlap case and keeps the lock short. Confirm payment once, even on a retry."
		}
	}
	if strings.Contains(request, "How would you test that?") {
		if name != "claude" || phase != "direct" || !slices.ContainsFunc(data.History, func(m message) bool {
			return m.Author != "user" && strings.Contains(m.Text, "expiring hold")
		}) {
			fail("fixture follow-up missing earlier assistant context")
		}
		return "Run a concurrent checkout test with two clients attempting to reserve the same table and time. Exactly one should succeed.\n\n- Release an expired hold and confirm a new checkout can acquire it.\n- Retry a checkout with the same idempotency key and verify no duplicate reservation.\n- Measure checkout latency and compare it against your baseline."
	}
	switch phase {
	case "open":
		return "Use the database as the final authority. Availability checks alone are vulnerable to two customers selecting the same slot at once.\n\n1. Add a unique index on active reservations for each table and time slot.\n2. Create a short-lived, expiring hold in a single transaction when checkout begins.\n3. Confirm the existing hold when payment succeeds, using an idempotency key.\n\nKeep availability reads fast and let the constraint resolve races. Return a clear alternative when a slot is taken."
	case "respond", "critique":
		if len(data.Current) < 2 || !strings.Contains(data.Current[1].Text, "unique index") {
			fail("fixture critique missing initial answer")
		}
		return "The unique index is the right starting point. A unique start time alone still allows overlapping reservations.\n\nUse discrete slots or an exclusion constraint. Release expired holds explicitly and keep the payment call outside the transaction."
	case "rebut":
		return "I agree about expired holds and overlapping time windows. Use a database constraint covering discrete occupied slots, with explicit state transitions inside a short transaction. Keep payment confirmation idempotent."
	case "check":
		return "The revised design protects overlapping slots and makes expiration explicit. Test race conditions during hold release, late payment confirmation and retry. Avoid locking the table through external payment processing."
	case "independent":
		if name == "codex" {
			return "Use a unique index over active discrete slots and an expiring hold. Acquire and release reservations in short transactions, and confirm payment idempotently."
		}
		return "Prefer a reservation constraint enforced by the database, plus explicit expiration of temporary holds. Test two simultaneous clients and measure contention."
	case "conclude":
		if len(data.Current) < 3 {
			fail("fixture conclusion missing both participant replies")
		}
		return "Use an expiring hold for every occupied slot. Claude’s point about overlapping reservations changes the design.\n\n1. Reserve all required slots in one short transaction.\n2. Take payment after releasing the database lock.\n3. Confirm once, even if the payment provider retries.\n\nTest two simultaneous checkouts, expired holds and late payments before rollout."
	case "direct":
		return "Use a short transaction to acquire an expiring hold and confirm it idempotently after payment. Test concurrent reservations and expired holds."
	default:
		fail("fixture unexpected phase")
		return ""
	}
}

func writeReply(name, reply string) {
	out := json.NewEncoder(os.Stdout)
	if name == "claude" {
		builtins := []map[string]string{}
		for _, suffix := range []string{"agents-md", "telemetry", "privacy", "plugin-authoring", "flag-gate", "flag", "verbs"} {
			name := "cc-plugin-" + suffix
			builtins = append(builtins, map[string]string{"name": name, "path": "builtin", "source": name + "@builtin"})
		}
		out.Encode(map[string]any{"type": "system", "subtype": "init", "tools": []string{}, "plugins": builtins, "mcp_servers": []string{}, "apiKeySource": "none"})
		out.Encode(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []map[string]string{{"type": "text", "text": reply}}}})
		out.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": reply, "num_turns": 1, "stop_reason": "end_turn"})
		return
	}
	fmt.Println(`{"type":"thread.started","thread_id":"fixture"}`)
	// Codex 0.179 reports the disabled host before it starts the text turn.
	out.Encode(map[string]any{"type": "item.completed", "item": map[string]string{
		"type": "error", "message": "Code Mode is unavailable because code-mode host is disabled. Code mode will fail closed; enable `features.code_mode_host` and install `codex-code-mode-host`.",
	}})
	fmt.Println(`{"type":"turn.started"}`)
	out.Encode(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "phase": "final_answer", "text": reply}})
	fmt.Println(`{"type":"turn.completed"}`)
}
