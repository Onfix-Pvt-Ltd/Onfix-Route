// Windows browser fixture. Build under three different filenames to exercise
// actual tool lookup, CLI probes, launch arguments, ConPTY input and teardown.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	exe, _ := os.Executable()
	name := strings.TrimSuffix(filepath.Base(exe), ".exe")
	args := strings.Join(os.Args[1:], " ")
	switch name + " " + args {
	case "claude auth status --json":
		fmt.Print(`{"authMethod":"claude.ai","loggedIn":true,"subscriptionType":"pro"}`)
		return
	case "claude plugin marketplace list --json":
		fmt.Print(`[{"name":"openai-codex","source":"github","repo":"openai/codex-plugin-cc"}]`)
		return
	case "claude plugin list --json":
		fmt.Print(`[{"id":"codex@openai-codex","scope":"user","enabled":true}]`)
		return
	case "node --version":
		fmt.Print("v22.17.1")
		return
	case "codex login status":
		if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "api")); err == nil {
			fmt.Fprint(os.Stderr, "Logged in using an API key - private")
			return
		}
		fmt.Fprintln(os.Stderr, "Logged in using ChatGPT")
		return
	}
	dir, _ := os.Getwd()
	if filepath.Base(dir) != "SmartServe" || os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("LLMR_HOME") != "" || strings.Contains(args, "Reservation form") {
		os.Exit(3)
	}
	if strings.HasPrefix(args, "exec ") || strings.HasPrefix(args, "-p ") {
		exchange(name, args)
		return
	}
	role := "Codex"
	if name == "claude" && strings.HasPrefix(args, "--setting-sources user --permission-mode default") {
		role = "Claude Code"
		if strings.Contains(args, "codex:codex-rescue") {
			role += " + Codex"
		}
	} else if name != "codex" || !strings.Contains(args, `forced_login_method="chatgpt"`) {
		os.Exit(4)
	}
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil || windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
		os.Exit(6)
	}
	fmt.Printf("\x1b[36m%s\x1b[0m   /   SmartServe   /   Offline test\r\n\r\n", role)
	fmt.Print("Ready for your task\r\n> ")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if scanner.Text() == "quit" {
			return
		}
		fmt.Print("\r\nTask received\r\n")
		if role == "Claude Code + Codex" {
			fmt.Print("\x1b[38;5;216mClaude Code\x1b[0m   I’ll check the form layout and ask Codex to review keyboard access.\r\n\r\n")
			fmt.Print("\x1b[38;5;111mCodex\x1b[0m         Review the focus order when the time picker closes.\r\n\r\n")
			fmt.Print("\x1b[38;5;216mClaude Code\x1b[0m   I’ll add that to the regression checks.\r\n\r\n")
		}
		fmt.Print("> ")
	}
}

func exchange(name, args string) {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 32768))
	var a struct {
		Task, Role, Handoff, Partner string
		Round                        int
	}
	start := strings.Index(string(raw), "Assignment JSON follows.\n")
	if err != nil || start < 0 || json.Unmarshal(raw[start+len("Assignment JSON follows.\n"):], &a) != nil || name == a.Partner {
		os.Exit(23)
	}
	edit := a.Role == "implement"
	if name == "codex" {
		if !strings.Contains(args, `forced_login_method="chatgpt"`) || !strings.Contains(args, "--json") ||
			strings.Contains(args, "workspace-write") != edit || strings.Contains(args, "--sandbox read-only") == edit {
			os.Exit(24)
		}
	} else if name != "claude" || !strings.Contains(args, "--restricted") || !strings.Contains(args, "--output-format json") || strings.Contains(args, ",Edit,Write") != edit {
		os.Exit(25)
	}
	if strings.Contains(a.Task, "Hold loop") {
		time.Sleep(time.Minute)
		return
	}
	status, summary := "ready", "Adjusted the reservation form layout."
	switch {
	case edit && a.Round == 2:
		if !strings.Contains(a.Handoff, "Keyboard focus") {
			os.Exit(26)
		}
		summary = "Focus restored after closing the picker."
	case !edit && a.Round == 1:
		if !strings.Contains(a.Handoff, "reservation form layout") {
			os.Exit(27)
		}
		status, summary = "changes", "Keyboard focus should return to the time picker."
	case !edit:
		if !strings.Contains(a.Handoff, "Focus restored") {
			os.Exit(28)
		}
		status, summary = "approved", "The layout and keyboard navigation meet the request."
	}
	report, _ := json.Marshal(map[string]string{"status": status, "summary": summary})
	out := json.NewEncoder(os.Stdout)
	if name == "claude" {
		out.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": string(report)})
	} else {
		fmt.Println(`{"type":"thread.started","thread_id":"fixture"}`)
		fmt.Println(`{"type":"turn.started"}`)
		out.Encode(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": string(report)}})
		fmt.Println(`{"type":"turn.completed"}`)
	}
}
