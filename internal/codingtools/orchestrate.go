package codingtools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"llmr.local/internal/agentbridge"
)

const turnPrompt = "Immediately call get_task on the llmr_turn MCP server to receive your assignment. Follow its role, scope and restrictions using the installed native tools and normal permission prompts. Do not switch accounts, use API keys, buy usage or disclose bridge credentials. Stop if the assignment is unavailable. When your assigned work is complete or blocked, call submit_result on llmr_turn with a concise, truthful summary of the outcome, findings and verification, up to 2000 characters. Do not include credentials or private data in that report."

// CheckAgentSetup checks both participants without starting any program.
// A local incompatibility on the second turn should not cost a first turn.
// Each launch still uses fresh settings, executable and sign-in checks.
func CheckAgentSetup(dir string, connected bool) error {
	p, err := newPair(dir)
	if err != nil {
		return err
	}
	return p.agentSetup(connected)
}

func (p *pairSession) agentSetup(connected bool) error {
	if p.claude.path == "" || p.codex.path == "" {
		return errors.New("Install both Codex and Claude Code outside this project and refresh Coding tools.")
	}
	if reason := billingBlock(p.home, p.project); reason != "" {
		return errors.New(reason)
	}
	if connected {
		if len(p.claude.prefix) != 0 || len(p.codex.prefix) != 0 {
			return errors.New("Connected tools require native Claude Code and Codex executables on PATH. Turn off connected tools to use project only.")
		}
		if reason := p.agentServerBlock(); reason != "" {
			return errors.New(reason)
		}
		return nil
	}
	_, _, err := p.projectCommand("codex", false)
	return err
}

// Keep the actual assignment and capability off the command line. These
// per-invocation overlays leave the installed tools' own integrations intact.
func (p *pairSession) agentCommand(tool, executable, pipeName string) (command, []string, error) {
	if !filepath.IsAbs(executable) || pipeName == "" {
		return command{}, nil, errEmbedded
	}
	switch tool {
	case "codex":
		if len(p.codex.prefix) != 0 {
			return command{}, nil, errors.New("Install the native Codex executable and put it on PATH for connected collaboration.")
		}
		// JSON-quoted strings are also TOML basic strings, including Windows
		// backslashes and spaces. The pipe name is not a credential.
		path, _ := json.Marshal(executable)
		args, _ := json.Marshal([]string{"agent-bridge", pipeName})
		server := `mcp_servers.llmr_turn={command=` + string(path) + `,args=` + string(args) + `,enabled=true,required=true}`
		return p.codex, []string{"--no-daemon", "-c", `forced_login_method="chatgpt"`, "-c", `model_provider="openai"`,
			"--ask-for-approval", "on-request", "-c", server, "--", turnPrompt}, nil
	case "claude":
		if len(p.claude.prefix) != 0 {
			return command{}, nil, errors.New("Install the native Claude Code executable and put it on PATH for connected collaboration.")
		}
		server, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
			"llmr_turn": map[string]any{
				"type": "stdio", "command": executable, "args": []string{"agent-bridge", pipeName}, "alwaysLoad": true,
			},
		}})
		if err != nil {
			return command{}, nil, errEmbedded
		}
		return p.claude, []string{"--setting-sources", "user", "--permission-mode", "manual",
			"--settings", `{"forceLoginMethod":"claudeai"}`, "--mcp-config", string(server), "--", turnPrompt}, nil
	default:
		return command{}, nil, errEmbedded
	}
}

func agentEnv(base []string) []string {
	env := make([]string, 0, len(base)+2)
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if key != "TERM" && key != "COLORTERM" && !strings.HasPrefix(key, "LLMR_") {
			env = append(env, entry)
		}
	}
	return append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// A saved server with the same name could supply unwanted fields during a
// config layer merge. Reserve the name in the user and repository layers.
func (p *pairSession) agentServerBlock() string {
	check := func(b []byte) string {
		var config struct {
			Servers map[string]any `toml:"mcp_servers"`
		}
		if toml.Unmarshal(b, &config) != nil {
			return checkSettings
		}
		for name := range config.Servers {
			if strings.EqualFold(name, "llmr_turn") {
				return "Rename the existing llmr_turn MCP server in Codex settings before starting collaboration."
			}
		}
		return ""
	}
	if reason := inspectSettings(p.home, ".codex", "config.toml", check); reason != "" {
		return reason
	}
	for dir := p.project; ; dir = filepath.Dir(dir) {
		if dir != p.home {
			if reason := inspectSettings(dir, ".codex", "config.toml", check); reason != "" {
				return reason
			}
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

func (p *pairSession) agentAccounts(ctx context.Context, valid func() bool) (PairStatus, error) {
	var empty PairStatus
	if ctx.Err() != nil || !valid() {
		return empty, errAccount
	}
	// In particular, do not run even the login-status CLI in an environment
	// where a configured credential helper or alternate provider was found.
	if reason := billingBlock(p.home, p.project); reason != "" {
		return empty, errors.New(reason)
	}
	status := p.inspect(ctx, false)
	if ctx.Err() != nil || !valid() {
		return empty, errAccount
	}
	if !status.Ready && status.Reason != "" {
		return empty, errors.New(status.Reason)
	}
	if !status.Ready || !status.CanLaunch {
		return empty, errEmbedded
	}
	if reason := billingBlock(p.home, p.project); reason != "" {
		return empty, errors.New(reason)
	}
	return status, nil
}

// RunAgentTurn drives a fresh native interactive assistant in the approved
// project. Its result is accepted only through this turn's local MCP bridge.
// The caller supplies a fresh terminal input channel for each turn.
func RunAgentTurn(ctx context.Context, dir, tool, brief string, valid func() bool, stream NativeIO, pickedUp func()) (string, error) {
	if !ValidSize(stream.Cols, stream.Rows) || stream.Ready == nil || stream.Output == nil || valid == nil || (tool != "codex" && tool != "claude") {
		return "", errEmbedded
	}
	p, err := newPair(dir)
	if err != nil {
		return "", err
	}
	executable, err := os.Executable()
	if err != nil {
		return "", errEmbedded
	}
	before, err := p.agentAccounts(ctx, valid)
	if err != nil {
		return "", err
	}
	if tool == "codex" {
		if reason := p.agentServerBlock(); reason != "" {
			return "", errors.New(reason)
		}
	}
	bridge, err := agentbridge.New(ctx, brief)
	if err != nil {
		return "", err
	}
	defer bridge.Close()
	bootstrap, err := bridge.Bootstrap(ctx)
	if err != nil {
		return "", err
	}
	defer bootstrap.Close()
	c, args, err := p.agentCommand(tool, executable, bootstrap.Name())
	if err != nil {
		return "", err
	}
	if c.path == "" {
		return "", errEmbedded
	}
	env := agentEnv(p.env)
	stream.Spawned = bootstrap.SetParent

	result, err := awaitAgentTurn(ctx, valid, stream, pickedUp, bridge.PickedUp(), bridge.Result(),
		func(turnCtx context.Context, native NativeIO) error {
			return runEmbedded(turnCtx, c, args, p.project, env, native)
		})
	bootstrap.Close()
	bridge.Close()
	if err != nil {
		return "", err
	}
	// Termination is complete before probing again or returning a handoff;
	// the old console cannot interfere with the newly selected assistant.
	after, err := p.agentAccounts(ctx, valid)
	if err != nil {
		return "", err
	}
	for i, beforeTool := range before.Tools {
		if beforeTool != after.Tools[i] {
			return "", errAccount
		}
	}
	return result, nil
}

func awaitAgentTurn(ctx context.Context, valid func() bool, stream NativeIO, pickedUp func(), pickup <-chan struct{}, results <-chan string, launch func(context.Context, NativeIO) error) (string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if runCtx.Err() != nil || !valid() {
		return "", errAccount
	}

	// Isolate writes to this pseudoconsole and stop on a disconnected input
	// channel. Never close its private channel while runEmbedded can read it.
	input := make(chan NativeInput)
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		for {
			select {
			case <-runCtx.Done():
				return
			case in, ok := <-stream.Input:
				if !ok {
					cancel()
					return
				}
				select {
				case input <- in:
				case <-runCtx.Done():
					return
				}
			}
		}
	}()
	native := stream
	native.Input = input
	exited := make(chan error, 1)
	go func() { exited <- launch(runCtx, native) }()
	defer func() {
		cancel()
		<-forwarded
	}()
	stopped := false
	defer func() {
		cancel()
		if !stopped {
			<-exited
		}
	}()

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	notifyPickup := func() {
		if pickup != nil {
			pickup = nil
			if pickedUp != nil {
				pickedUp()
			}
		}
	}
	accept := func(result string, ok bool) (string, error) {
		if runCtx.Err() != nil || !valid() {
			return "", errAccount
		}
		if !ok || strings.TrimSpace(result) == "" {
			return "", errReport
		}
		// The bridge guarantees pickup precedes result. Deliver the event
		// once even when both channels are ready in the same scheduler turn.
		notifyPickup()
		return result, nil
	}
	for {
		select {
		case <-runCtx.Done():
			return "", errAccount
		case <-tick.C:
			if !valid() {
				return "", errAccount
			}
		case <-pickup:
			notifyPickup()
		case result, ok := <-results:
			return accept(result, ok)
		case err := <-exited:
			stopped = true
			if runCtx.Err() != nil || !valid() {
				return "", errAccount
			}
			if err != nil {
				return "", err
			}
			select {
			case result, ok := <-results:
				return accept(result, ok)
			default:
				return "", errTurn
			}
		}
	}
}
