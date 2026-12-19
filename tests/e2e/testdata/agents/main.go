// Offline native CLI fixture used by the collaboration browser tests.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type object = map[string]any

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(2)
}

func exists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		fail("missing fixture executable")
	}
	name := strings.TrimSuffix(filepath.Base(exe), ".exe")
	args := os.Args[1:]
	bin := filepath.Dir(exe)
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "AWS_ACCESS_KEY_ID", "LLMR_HOME", "LLMR_TEST_SECRET", "LLMR_TURN_SECRET", "LLMR_TURN_ENDPOINT"} {
		if _, present := os.LookupEnv(key); present {
			fail("unsafe inherited environment")
		}
	}
	switch name + " " + strings.Join(args, " ") {
	case "codex login status":
		if exists(filepath.Join(bin, "signed-out")) {
			fmt.Fprintln(os.Stderr, "Not logged in")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "Logged in using ChatGPT")
		return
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
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "Phase: ") || strings.Contains(joined, "SABLE") || strings.Contains(joined, "WaitCase") {
		fail("task leaked into arguments")
	}
	if strings.Contains(joined, "agent-bridge") {
		if strings.Contains(joined, "LLMR_TURN_") || strings.Contains(joined, "127.0.0.1:") || regexp.MustCompile(`llmr_[a-f0-9]{64}`).MatchString(joined) {
			fail("credential in native arguments")
		}
		executable, pipe := configuredBridge(name, args)
		connected(executable, pipe, joined)
		return
	}
	input, err := io.ReadAll(io.LimitReader(os.Stdin, 12<<20))
	if err != nil {
		fail("missing focused assignment")
	}
	if strings.Contains(joined, string(input)) {
		fail("focused assignment leaked into arguments")
	}
	out := json.NewEncoder(os.Stdout)
	withImages := strings.Contains(string(input), "VisionSample")
	if withImages {
		if name == "claude" {
			var req struct {
				Message struct {
					Content []struct {
						Text   string
						Source struct{ Data string }
					}
				}
			}
			if option(args, "--input-format") != "stream-json" || json.Unmarshal(input, &req) != nil || len(req.Message.Content) != 2 || !strings.HasPrefix(req.Message.Content[1].Source.Data, "iVBOR") {
				fail("missing Claude picture")
			}
			input = []byte(req.Message.Content[0].Text)
		} else {
			path := option(args, "--image")
			if !strings.HasPrefix(filepath.Base(path), "llmr-picture-") {
				fail("unsafe picture path")
			}
			data, err := os.ReadFile(path)
			if err != nil || !strings.HasPrefix(string(data), "\x89PNG") {
				fail("missing Codex picture")
			}
		}
	}
	if strings.HasPrefix(string(input), "Answer as a text-only participant.") || strings.HasPrefix(string(input), "Answer using the conversation and supplied images only.") {
		text := reply(string(input))
		if name == "claude" && option(args, "--output-format") == "stream-json" {
			out.Encode(object{"type": "system", "subtype": "init", "tools": []string{}, "plugins": []string{}, "mcp_servers": []string{}, "apiKeySource": "none"})
			out.Encode(object{"type": "assistant", "message": object{"role": "assistant", "content": []object{{"type": "text", "text": text}}}})
			out.Encode(object{"type": "result", "subtype": "success", "is_error": false, "result": text, "num_turns": 1, "stop_reason": "end_turn"})
			return
		}
		if name == "codex" && strings.Contains(joined, "--disable code_mode") {
			out.Encode(object{"type": "thread.started", "thread_id": "fixture"})
			out.Encode(object{"type": "turn.started"})
			out.Encode(object{"type": "item.completed", "item": object{"type": "agent_message", "phase": "final_answer", "text": text}})
			out.Encode(object{"type": "turn.completed"})
			return
		}
		fail("wrong text-only tool configuration")
	}
	switch name {
	case "claude":
		if !slices.Contains(args, "-p") || option(args, "--output-format") != "json" && !withImages {
			fail("invalid focused Claude invocation")
		}
		out.Encode(object{"type": "result", "subtype": "success", "num_turns": 1, "is_error": false, "result": reply(string(input))})
	case "codex":
		if len(args) == 0 || args[0] != "exec" || !slices.Contains(args, "--json") {
			fail("invalid focused Codex invocation")
		}
		out.Encode(object{"type": "thread.started", "thread_id": "fixture"})
		out.Encode(object{"type": "turn.started"})
		if !slices.Contains(args, "code_mode_host") || strings.Contains(joined, "--disable code_mode") {
			fail("required local Code Mode host disabled")
		}
		out.Encode(object{"type": "item.started", "item": object{"type": "tool_call", "tool": "exec", "id": "outer"}})
		if strings.Contains(string(input), "DiagnosticCase") {
			out.Encode(object{"type": "item.completed", "item": object{"type": "tool_call", "tool": "fixture_reader", "namespace": "unknown", "arguments": "never-include", "command": "private-command"}})
			return
		}
		out.Encode(object{"type": "item.completed", "item": object{"type": "command_execution", "aggregated_output": "never-include"}})
		out.Encode(object{"type": "item.completed", "item": object{"type": "tool_call", "tool": "exec", "id": "outer"}})
		out.Encode(object{"type": "item.completed", "item": object{"type": "agent_message", "phase": "final_answer", "text": reply(string(input))}})
		out.Encode(object{"type": "turn.completed"})
	default:
		fail("unknown CLI fixture")
	}
}

func option(args []string, key string) string {
	for i := 1; i < len(args); i++ {
		if args[i-1] == key {
			return args[i]
		}
	}
	return ""
}

func configuredBridge(name string, args []string) (string, string) {
	var path string
	var bridgeArgs []string
	switch name {
	case "codex":
		const prefix = "mcp_servers.llmr_turn={command="
		for i, arg := range args {
			if i == 0 || args[i-1] != "-c" || !strings.HasPrefix(arg, prefix) {
				continue
			}
			command, config, ok := strings.Cut(strings.TrimPrefix(arg, prefix), ",args=")
			if !ok || json.NewDecoder(strings.NewReader(config)).Decode(&bridgeArgs) != nil || json.Unmarshal([]byte(command), &path) != nil {
				fail("invalid Codex stdio configuration")
			}
		}
	case "claude":
		var cfg struct {
			MCPServers map[string]struct {
				Command, Type string
				Args          []string
				Env           map[string]string
			}
		}
		if json.Unmarshal([]byte(option(args, "--mcp-config")), &cfg) != nil {
			fail("invalid Claude MCP configuration")
		}
		srv := cfg.MCPServers["llmr_turn"]
		if srv.Type != "stdio" || len(srv.Env) != 0 {
			fail("invalid Claude stdio configuration")
		}
		path = srv.Command
		bridgeArgs = srv.Args
	}
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "llmr.exe") || !exists(path) {
		fail("missing LLMR executable")
	}
	if len(bridgeArgs) != 2 || bridgeArgs[0] != "agent-bridge" || !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(bridgeArgs[1]) {
		fail("invalid bridge child arguments")
	}
	return path, bridgeArgs[1]
}

type response struct {
	ID      int
	JSONRPC string
	Error   json.RawMessage
	Result  struct {
		ProtocolVersion string
		Tools           []struct{ Name string }
		Content         []struct{ Type, Text, Data, MimeType string }
		IsError         bool
	}
}

func connected(executable, pipe, args string) {
	cmd := exec.Command(executable, "agent-bridge", pipe)
	in, err := cmd.StdinPipe()
	if err != nil {
		fail("bridge stdin unavailable")
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		fail("bridge process unavailable")
	}
	enc, dec := json.NewEncoder(in), json.NewDecoder(out)
	id := 0
	call := func(method string, params object) response {
		id++
		if enc.Encode(object{"jsonrpc": "2.0", "id": id, "method": method, "params": params}) != nil {
			fail("could not send bridge method")
		}
		var resp response
		if dec.Decode(&resp) != nil || resp.JSONRPC != "2.0" || resp.ID != id || resp.Error != nil || resp.Result.IsError {
			fail("bridge method failed")
		}
		return resp
	}
	init := call("initialize", object{"protocolVersion": "2025-11-25", "clientInfo": object{"name": "fixture", "version": "1"}, "capabilities": object{}})
	if init.Result.ProtocolVersion != "2025-11-25" {
		fail("protocol negotiation failed")
	}
	if enc.Encode(object{"jsonrpc": "2.0", "method": "notifications/initialized"}) != nil {
		fail("could not initialize tools")
	}
	tools := call("tools/list", object{}).Result.Tools
	if len(tools) != 2 || tools[0].Name != "get_task" || tools[1].Name != "submit_result" {
		fail("unexpected bridge tools")
	}
	task := call("tools/call", object{"name": "get_task", "arguments": object{}}).Result.Content
	if len(task) == 2 && strings.Contains(task[0].Text, "VisionSample") && task[1].Type == "image" && task[1].MimeType == "image/png" && strings.HasPrefix(task[1].Data, "iVBOR") {
		task = task[:1]
	} else if len(task) > 0 && strings.Contains(task[0].Text, "VisionSample") {
		fail("missing native image")
	}
	if len(task) != 1 || task[0].Type != "text" || task[0].Text == "" || strings.Contains(args, task[0].Text) {
		fail("invalid task delivery")
	}
	fmt.Println("Fixture picked up its assigned task.")
	summary := reply(task[0].Text)
	call("tools/call", object{"name": "submit_result", "arguments": object{"summary": summary}})
	in.Close()
	if cmd.Wait() != nil {
		fail("bridge process did not finish")
	}
}

var phasePattern = regexp.MustCompile(`Phase: (investigate|challenge|decide|plan|implement|review)\b`)

func reply(brief string) string {
	if strings.Contains(brief, "VisionSample") {
		for _, text := range []string{"Sample caption", "PDF marker", "Word marker", "Test marker", "Folder marker"} {
			if !strings.Contains(brief, text) {
				fail("attachment snapshot missing")
			}
		}
	}
	if strings.Contains(brief, "WaitCase") {
		for {
			time.Sleep(time.Minute)
		}
	}
	match := phasePattern.FindStringSubmatch(brief)
	if len(match) != 2 {
		fail("missing collaboration phase")
	}
	if strings.Contains(brief, "SmartServe") && strings.Contains(brief, "context=") && match[1] != "investigate" && match[1] != "plan" {
		if !strings.Contains(brief, "Orchid") {
			fail("missing local report")
		}
		if match[1] == "review" && exists("demo.txt") && strings.Contains(brief, "Critique AMBER") {
			return "APPROVE Verified SABLE, Orchid and AMBER in this project."
		}
	}
	switch match[1] {
	case "investigate", "plan":
		return "Proposal SABLE"
	case "challenge", "implement":
		if !strings.Contains(brief, "Proposal SABLE") {
			fail("missing first handoff")
		}
		if match[1] == "implement" {
			if !exists("fixture.txt") {
				fail("missing scratch project marker")
			}
			file, err := os.OpenFile("demo.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				fail("could not create scratch result")
			}
			_, err = io.WriteString(file, "Critique AMBER\n")
			if closeErr := file.Close(); err != nil || closeErr != nil {
				fail("could not save scratch result")
			}
		}
		return "Critique AMBER"
	case "decide", "review":
		if !strings.Contains(brief, "Proposal SABLE") || !strings.Contains(brief, "Critique AMBER") {
			fail("missing prior handoffs")
		}
		return "Decision SABLE AMBER"
	}
	fail("unknown phase")
	return ""
}
