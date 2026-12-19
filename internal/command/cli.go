package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"llmr.local/internal/agentbridge"
	"llmr.local/internal/chat"
	"llmr.local/internal/codex"
	"llmr.local/internal/connect"
	"llmr.local/internal/gateway"
)

const help = `LLMR  ·  Local gateway for Chat, Responses, Messages, Codex and Claude Code

  llmr --version                  Show the installed LLMR version
  llmr start [-port 8787] [-open] Start locally and optionally open the dashboard
  llmr start -chat                Open Chat with provider and model selection
  llmr start -groups              Open subscription group chat
  llmr start -agents              Coordinate native agents in a project
  llmr start -projects            Open local projects and coding tools
  llmr login | key                Print the admin link or app key
  llmr status | models | receipts Show active route, connections, or activity
  llmr preview                    Explain the next route without inference
  llmr test                       Stream a short connection check
  llmr practice                   Try setup, outage recovery and undo in isolation
  llmr study -h                   Plan and score a moderated first-use comparison
  llmr discover [-kind RUNTIME]   Query local ollama, lmstudio or llamacpp
  llmr add -kind custom -url URL -model ID [-label NAME] [-key-env VARIABLE]
  llmr add -h                     Pricing, budgets, deadlines and GPU sharing
  llmr verify -id ID              Verify the native protocol, may cost money
  llmr conformance -h             Inspect and test a custom adapter with a cap
  llmr claude connect -id ID      Preview an independent Claude Code connection
  llmr claude run [-- ARGS...]    Launch with an isolated Messages profile
  llmr claude -h                  Check, launch or disconnect Claude Code
  llmr codex connect [-apply]     Preview or verify and install a named profile
  llmr codex run [-- ARGS...]     Run Codex with the llmr profile
  llmr codex check | status       Verify the tool loop or inspect the profile
  llmr codex disconnect           Remove the unchanged llmr profile
  llmr sessions | end -id ID      Inspect sessions or retire a thread
  llmr compare demo | -h          Test models, review costs and manage pilots
  llmr rollout status | -h        Inspect, review and advance invoice rollout stages
  llmr outcomes status | -h       Inspect application ratings and grader reviews
  llmr lab -h                     Explore routing evidence and whole-task benchmarks
  llmr pin -id ID | undo          Select a verified model or restore a prior pin
  llmr policy -local-only=true    Block remote destinations, false allows them
  llmr remove -id ID | clear      Remove an inactive model or clear activity
  llmr connect -file .env         Preview reversible app settings
  llmr connect -file .env -apply  Verify the pin and apply the settings
  llmr disconnect -file .env      Restore settings, preserving user changes
  llmr bench -h                   Run the phase-one comparison and grading suite

Use -dir PATH or LLMR_HOME to select a state directory for gateway commands.
Hosted calls can incur charges. New profiles start with a simulated demo.
`

type client struct {
	control
	http *http.Client
	ctx  context.Context
}

func (c client) call(path string, in, out any) error {
	method := "GET"
	if in != nil {
		method = "POST"
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(c.ctx, method, c.base()+"/admin/"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New("gateway unreachable. Check that llmr start is running")
	}
	defer res.Body.Close()
	d := json.NewDecoder(io.LimitReader(res.Body, 12<<20))
	if res.StatusCode != 200 {
		var problem struct{ Error struct{ Message string } }
		if d.Decode(&problem) == nil && problem.Error.Message != "" {
			return errors.New(problem.Error.Message)
		}
		return fmt.Errorf("gateway replied HTTP %d", res.StatusCode)
	}
	return d.Decode(out)
}

func (c client) stream(key string, w io.Writer) error {
	h, err := chat.NewHTTP(c.base()+"/v1", key)
	if err != nil {
		return err
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(c.ctx, 65*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"stream": true, "model": "auto", "max_tokens": 32, "stream_options": map[string]bool{"include_usage": true}, "messages": []map[string]string{{"role": "user", "content": gateway.VerifyMessage}}})
	seen, finished := false, false
	err = h.Stream(ctx, body, func(e chat.Event) error {
		if e.Text != "" {
			seen = true
			fmt.Fprint(w, strings.Map(func(r rune) rune {
				if r < ' ' && r != '\n' {
					return -1
				}
				return r
			}, e.Text))
		}
		if e.Finish == "stop" {
			finished = true
		}
		return nil
	})
	fmt.Fprintln(w)
	if err != nil {
		return fmt.Errorf("stream verification failed. Inspect Activity for the decision receipt. %w", err)
	}
	if !seen || !finished {
		return errors.New("expected a complete streamed text reply")
	}
	return nil
}

func defaultDir() string {
	if v := os.Getenv("LLMR_HOME"); v != "" {
		return v
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "LLMR")
}

func Run(ctx context.Context, args []string, w io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(w, help)
		return nil
	}
	cmd := args[0]
	if cmd == "version" || cmd == "--version" {
		fmt.Fprintln(w, "LLMR 0.1.0")
		return nil
	}
	if cmd == "agent-bridge" {
		if len(args) != 2 {
			return errors.New("The agent bridge is started by Native agents.")
		}
		return agentbridge.ServeChild(ctx, args[1], os.Stdin, w)
	}
	if cmd == "practice" {
		return runPractice(ctx, args[1:], w)
	}
	if cmd == "study" {
		return runStudy(args[1:], w)
	}
	if cmd == "outcomes" {
		return runOutcomes(ctx, args[1:], w)
	}
	if cmd == "conformance" && (len(args) == 1 || args[1] == "-h" || args[1] == "--help" || args[1] == "help") {
		fmt.Fprint(w, conformanceHelp)
		return nil
	}
	if cmd == "compare" && (len(args) == 1 || args[1] == "-h" || args[1] == "--help" || args[1] == "help") {
		fmt.Fprint(w, compareHelp)
		return nil
	}
	if cmd == "lab" && (len(args) == 1 || args[1] == "-h" || args[1] == "--help" || args[1] == "help") {
		fmt.Fprint(w, labHelp)
		return nil
	}
	if cmd == "rollout" && (len(args) == 1 || args[1] == "-h" || args[1] == "--help" || args[1] == "help") {
		fmt.Fprint(w, rolloutHelp)
		return nil
	}
	var sub string
	var rateIn, rateOut float64
	if cmd == "codex" || cmd == "claude" {
		if len(args) < 2 || args[1] == "-h" || args[1] == "--help" {
			if cmd == "claude" {
				fmt.Fprint(w, claudeHelp)
			} else {
				fmt.Fprint(w, codexHelp)
			}
			return nil
		}
		sub = args[1]
		args = args[1:]
	}
	f := flag.NewFlagSet("llmr "+cmd, flag.ContinueOnError)
	f.SetOutput(w)
	dir := f.String("dir", defaultDir(), "private state directory")
	var id, file string
	var port int
	var local, apply, launch, openChat, openProjects, openGroups, openAgents, desktop bool
	var input gateway.ModelInput
	switch cmd {
	case "compare", "conformance", "lab", "rollout":
	case "discover":
		f.StringVar(&input.Kind, "kind", "ollama", "ollama, lmstudio or llamacpp")
	case "claude":
		if sub == "connect" || sub == "check" {
			f.StringVar(&id, "id", "", "verified Messages model ID")
		}
		if sub == "connect" {
			f.BoolVar(&apply, "apply", false, "save the dedicated launcher selection")
		}
	case "start":
		f.BoolVar(&desktop, "desktop", false, "desktop-owned gateway, stop when its input pipe closes")
		f.BoolVar(&launch, "open", false, "open the dashboard in the default browser")
		f.BoolVar(&openChat, "chat", false, "open the Chat workspace in the default browser")
		f.BoolVar(&openGroups, "groups", false, "open Group chat in the default browser")
		f.BoolVar(&openAgents, "agents", false, "open Native agents in the default browser")
		f.BoolVar(&openProjects, "projects", false, "open Projects in the default browser")
		f.IntVar(&port, "port", 8787, "loopback port, 0 chooses an available one")
	case "end":
		f.StringVar(&id, "id", "", "session handle from llmr sessions")
	case "pin", "verify", "remove":
		f.StringVar(&id, "id", "", "model connection ID")
	case "policy":
		f.BoolVar(&local, "local-only", true, "restrict inference to trusted loopback destinations")
	case "connect", "disconnect":
		f.StringVar(&file, "file", "", "explicit application .env file")
		if cmd == "connect" {
			f.BoolVar(&apply, "apply", false, "verify a stream then apply changes")
		}
	case "codex":
		if sub == "connect" {
			f.BoolVar(&apply, "apply", false, "run the two-request check and create the named profile")
		}
	case "add":
		f.StringVar(&input.Protocol, "protocol", "chat", "chat, responses (Codex), or messages (Claude Code)")
		f.StringVar(&input.GPUGroup, "gpu-group", "", "shared local GPU name")
		f.IntVar(&input.GPUSlots, "gpu-slots", 0, "shared concurrent request limit, defaults to 1 per group")
		f.Float64Var(&input.BudgetUSD, "budget-usd", 0, "cost ceiling per session or unidentified request")
		f.IntVar(&input.OutputLimit, "output-limit", 0, "maximum generated tokens per reply")
		f.IntVar(&input.DeadlineSeconds, "deadline-seconds", 0, "wall-clock budget across turns, 10 to 86400 seconds")
		f.Float64Var(&rateIn, "input-rate", -1, "USD per million input tokens")
		f.Float64Var(&rateOut, "output-rate", -1, "USD per million output tokens")
		f.StringVar(&input.Kind, "kind", "custom", "custom, openai, anthropic, gemini, ollama, lmstudio, llamacpp or vllm")
		f.StringVar(&input.BaseURL, "url", "", "compatible API base URL")
		f.StringVar(&input.Model, "model", "", "provider model ID")
		f.StringVar(&input.Label, "label", "", "display label")
		f.StringVar(&input.KeyEnv, "key-env", "", "provider key variable in the server environment")
	case "sessions", "key", "test", "login", "preview", "models", "clear", "undo", "status", "receipts":
	default:
		return errors.New("unknown command. Run llmr help")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if *dir == "" || f.NArg() != 0 && sub != "run" && cmd != "compare" && cmd != "conformance" && cmd != "lab" && cmd != "rollout" {
		return errors.New("check the command and state directory with llmr help")
	}
	if cmd == "lab" {
		rest := f.Args()
		if len(rest) > 0 && rest[0] == "tasks" {
			return runWholeTasks(ctx, *dir, rest[1:], w)
		}
		if len(rest) == 0 || len(rest) == 2 && (rest[1] == "-h" || rest[1] == "--help") {
			fmt.Fprint(w, labHelp)
			return nil
		}
	}
	if cmd == "rollout" {
		rest := f.Args()
		if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" ||
			len(rest) == 2 && (rest[1] == "-h" || rest[1] == "--help") {
			fmt.Fprint(w, rolloutHelp)
			return nil
		}
	}
	if cmd == "start" {
		if desktop {
			if launch || openChat || openGroups || openProjects || openAgents {
				return errors.New("desktop mode runs without a browser")
			}
			owned, stop := context.WithCancel(ctx)
			defer stop()
			go func() {
				_, _ = io.Copy(io.Discard, os.Stdin)
				stop()
			}()
			return start(owned, *dir, port, false, "", io.Discard)
		}
		var page string
		switch {
		case openChat && openProjects || openGroups && (openChat || openProjects) || openAgents && (openChat || openGroups || openProjects):
			return errors.New("choose only one of -chat, -groups, -agents or -projects")
		case openAgents:
			page = "agents"
		case openGroups:
			page = "groups"
		case openChat:
			page = "chat"
		case openProjects:
			page = "projects"
		}
		return start(ctx, *dir, port, launch || page != "", page, w)
	}
	if cmd == "disconnect" || cmd == "connect" {
		if file == "" {
			return errors.New("provide -file .env explicitly")
		}
		if cmd == "disconnect" {
			message, err := connect.Undo(*dir, file)
			if message != "" {
				fmt.Fprintln(w, message)
			}
			return err
		}
	}
	if cmd == "codex" && sub == "disconnect" {
		if _, err := os.Lstat(filepath.Join(*dir, "control.json")); os.IsNotExist(err) {
			if err = codex.New(*dir, "").Remove(); err != nil {
				return err
			}
			fmt.Fprintln(w, "Disconnected. The default Codex configuration is unchanged.")
			return nil
		}
	}
	ctl, err := readControl(*dir)
	if err != nil {
		return err
	}
	if cmd == "login" {
		fmt.Fprintln(w, ctl.link())
		return nil
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	c := client{ctl, &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 70 * time.Second}, ctx}
	var out any
	var in any = map[string]any{}
	path := cmd
	switch cmd {
	case "conformance":
		return c.conformance(f.Args(), w)
	case "claude":
		return c.claude(sub, *dir, id, apply, f.Args(), w)
	case "discover":
		switch input.Kind {
		case "ollama", "lmstudio", "llamacpp":
			path += "?kind=" + input.Kind
		default:
			return errors.New("choose ollama, lmstudio or llamacpp for discovery")
		}
	case "compare":
		return c.compare(f.Args(), w)
	case "lab":
		return c.lab(f.Args(), w)
	case "rollout":
		return c.rollout(f.Args(), w)
	case "codex":
		return c.codex(sub, apply, f.Args(), w)
	case "status", "models", "receipts", "sessions":
		var s map[string]any
		if err := c.call("state", nil, &s); err != nil {
			return err
		}
		if cmd == "status" {
			delete(s, "receipts")
			out = s
		} else {
			out = s[cmd]
		}
	case "key", "test", "connect":
		var v struct{ Key string }
		if err := c.call("key", nil, &v); err != nil {
			return err
		}
		if cmd == "key" {
			fmt.Fprintln(w, v.Key)
			return nil
		}
		var state gateway.State
		if err := c.call("state", nil, &state); err != nil {
			return err
		}
		if messagesPin(state) {
			if cmd == "test" {
				return c.claude("check", *dir, state.Pinned, false, nil, w)
			}
			return errors.New("use llmr claude connect or a native Messages client for this connection. OpenAI dotenv settings require Chat or Responses")
		}
		if cmd == "test" {
			if state.Codex.Ready {
				return c.checkCodex("check", state.Pinned, w)
			}
			return c.stream(v.Key, w)
		}
		info, err := connect.Preview(*dir, file, c.base()+"/v1", v.Key)
		if err != nil {
			return err
		}
		fmt.Fprintln(w, info)
		if !apply {
			if state.Codex.Ready {
				fmt.Fprintln(w, "No files changed. The pin requires a Responses client. Add -apply to send two checks of up to 128 tokens each and connect.")
			} else {
				fmt.Fprintln(w, "No files changed. Add -apply to verify a stream and connect.")
			}
			return nil
		}
		if state.Codex.Ready {
			if err = c.checkCodex("check", state.Pinned, w); err != nil {
				return err
			}
		} else if err = c.stream(v.Key, w); err != nil {
			return err
		}
		if _, err = connect.Apply(*dir, file, c.base()+"/v1", v.Key); err != nil {
			return err
		}
		fmt.Fprintln(w, "Connected. Restart the app to load its new settings.")
		return nil
	case "add":
		if input.Kind == "anthropic" {
			input.Protocol = "messages"
		}
		if input.BaseURL == "" {
			input.BaseURL = map[string]string{"anthropic": "https://api.anthropic.com/v1", "gemini": "https://generativelanguage.googleapis.com/v1beta/openai", "lmstudio": "http://127.0.0.1:1234/v1", "llamacpp": "http://127.0.0.1:8080/v1", "vllm": "http://127.0.0.1:8000/v1"}[input.Kind]
		}
		if input.GPUGroup != "" && input.GPUSlots == 0 {
			input.GPUSlots = 1
		}
		if rateIn != -1 || rateOut != -1 {
			input.InputRate = &rateIn
			input.OutputRate = &rateOut
		}
		if input.Kind == "ollama" && input.BaseURL == "" {
			input.BaseURL = "http://127.0.0.1:11434/v1"
		}
		if input.Kind == "openai" && input.BaseURL == "" {
			input.BaseURL = "https://api.openai.com/v1"
		}
		path = "models"
		in = input
	case "end":
		if id == "" {
			return errors.New("supply -id from llmr sessions")
		}
		path = "sessions/end"
		in = map[string]string{"id": id}
	case "verify", "pin", "remove":
		if id == "" {
			return errors.New("supply -id from llmr models")
		}
		if cmd == "remove" {
			path = "delete"
		}
		in = map[string]string{"id": id}
	case "policy":
		in = map[string]bool{"local_only": local}
	case "preview":
		var state gateway.State
		if err := c.call("state", nil, &state); err != nil {
			return err
		}
		if state.Codex.Ready {
			in = map[string]any{"model": "auto", "stream": true, "input": gateway.VerifyMessage}
			break
		}
		in = map[string]any{"model": "auto", "stream": true, "messages": []map[string]string{{"role": "user", "content": gateway.VerifyMessage}}}
		if messagesPin(state) {
			for _, m := range state.Models {
				if m.ID == state.Pinned {
					n := 128
					if m.OutputLimit > 0 {
						n = min(n, m.OutputLimit)
					}
					in.(map[string]any)["max_tokens"] = n
				}
			}
		}
	}
	if out == nil {
		if err := c.call(path, in, &out); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func messagesPin(state gateway.State) bool {
	for _, m := range state.Models {
		if m.ID == state.Pinned {
			return m.Protocol == "messages"
		}
	}
	return false
}
