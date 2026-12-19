package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"llmr.local/internal/gateway"
)

const claudeHelp = `Use Claude Code through a dedicated Messages connection

  llmr claude status                 Inspect the active model and readiness
  llmr claude connect -id ID         Preview a verified Messages connection
  llmr claude connect -id ID -apply  Save the selection without provider traffic
  llmr claude check [-id ID]         Check token counting and two streamed turns
  llmr claude run                    Open Claude Code in your project
  llmr claude run -- -p "TASK"       Run a single task
  llmr claude run -- --resume UUID   Resume a launcher session
  llmr claude disconnect             Revoke launcher keys and clear the selection

Use -dir PATH before -- to select a gateway. Checks can incur provider charges.
Your normal Claude settings, login and the shared application pin stay unchanged.
`

func (c client) claude(sub, dir, id string, apply bool, args []string, w io.Writer) error {
	var state gateway.State
	if err := c.call("state", nil, &state); err != nil {
		return err
	}
	p := state.Claude
	if id == "" {
		id = p.ID
	}
	switch sub {
	case "status":
		fmt.Fprintf(w, "Claude Code installed  %t\nConnected  %t\n%s\n", p.Installed, p.Connected, p.Message)
		for _, m := range state.Models {
			if m.ID == p.ID {
				fmt.Fprintf(w, "%s  ·  %s  ·  %s\n", m.Label, m.Model, m.BaseURL)
			}
		}
		if p.Current {
			fmt.Fprintln(w, p.Launch)
		}
		return nil
	case "connect":
		if id == "" {
			return errors.New("choose a Messages connection with -id from llmr models")
		}
		found := false
		for _, m := range state.Models {
			if m.ID != id {
				continue
			}
			if m.Protocol != "messages" || !m.Verified || m.NeedsKey || state.LocalOnly && !m.Local {
				return errors.New("verify an allowed Messages connection first with llmr verify -id ID")
			}
			found = true
			fmt.Fprintf(w, "Claude Code → LLMR → %s  ·  %s\n%s\n", m.Label, m.Model, m.BaseURL)
		}
		if !found {
			return errors.New("select a saved Messages connection with -id")
		}
		if !apply {
			fmt.Fprintln(w, "Preview only. Add -apply to connect without sending a request or changing the application pin.")
			return nil
		}
	case "check", "disconnect":
		if id == "" {
			return errors.New("no Claude Code connection selected. Run llmr claude status")
		}
	case "run":
		if !p.Current || !p.Installed || !p.Ready {
			return errors.New(p.Message)
		}
		return c.launchClaude(dir, state, args, w)
	default:
		return errors.New("use llmr claude -h for connection and launch commands")
	}
	var result any
	if err := c.call("claude/"+sub, map[string]string{"id": id}, &result); err != nil {
		return err
	}
	switch sub {
	case "connect":
		fmt.Fprintln(w, "Connected. In your project run", p.Launch)
	case "check":
		fmt.Fprintln(w, "Messages token counting, streaming, tool call and matching result passed.")
	case "disconnect":
		fmt.Fprintln(w, "Disconnected. Launcher keys revoked. Local Claude transcripts remain in the gateway state directory.")
	}
	return nil
}

// Discard inherited provider choices and credentials. The token is held in
// process memory and is valid only for this launch's native Messages routes.
func claudeEnv(source []string, state gateway.State, home, base, key, model string, limit int, bare bool) []string {
	remove := map[string]bool{"OPENAI_API_KEY": true, "LLMR_KEY": true, "LLMR_CODEX_KEY": true, "NO_PROXY": true, "DISABLE_AUTOUPDATER": true, "DISABLE_TELEMETRY": true}
	for _, m := range state.Models {
		if m.KeyEnv != "" {
			remove[strings.ToUpper(m.KeyEnv)] = true
		}
	}
	env := make([]string, 0, len(source)+20)
	for _, pair := range source {
		name, _, _ := strings.Cut(pair, "=")
		name = strings.ToUpper(name)
		if remove[name] || strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_") || strings.HasPrefix(name, "LLMR_PROVIDER_") || name == "CLAUDECODE" {
			continue
		}
		env = append(env, pair)
	}
	auth := "ANTHROPIC_AUTH_TOKEN="
	if bare {
		auth = "ANTHROPIC_API_KEY="
	}
	env = append(env, "CLAUDE_CONFIG_DIR="+home, "ANTHROPIC_BASE_URL="+base, auth+key, "ANTHROPIC_MODEL="+model, "ANTHROPIC_SMALL_FAST_MODEL="+model,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL="+model, "ANTHROPIC_DEFAULT_SONNET_MODEL="+model, "ANTHROPIC_DEFAULT_OPUS_MODEL="+model,
		"CLAUDE_CODE_SUBAGENT_MODEL="+model, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", "NO_PROXY=127.0.0.1,localhost,::1")
	if limit > 0 {
		env = append(env, "CLAUDE_CODE_MAX_OUTPUT_TOKENS="+strconv.Itoa(limit))
	}
	return env
}

func (c client) launchClaude(dir string, state gateway.State, args []string, w io.Writer) error {
	bare := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		option, _, _ := strings.Cut(arg, "=")
		switch option {
		case "--model", "--fallback-model", "--settings", "--setting-sources", "--remote", "--cloud", "--teleport", "--remote-control", "--bg", "--background", "--environment":
			return errors.New("the launcher controls local provider and model selection. Choose the connection with llmr claude connect")
		case "--bare":
			bare = true
		}
	}
	home, err := filepath.Abs(filepath.Join(dir, "claude"))
	if err != nil {
		return err
	}
	if info, e := os.Lstat(home); e == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return errors.New("the dedicated Claude home must be a regular directory")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	var grant struct {
		Key   string
		Model string
		Limit int `json:"output_limit"`
	}
	if err := c.call("claude/launch", map[string]string{"id": state.Claude.ID}, &grant); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), 2*time.Second)
		defer cancel()
		c.ctx = cleanup
		var out any
		_ = c.call("claude/release", map[string]string{"key": grant.Key}, &out)
	}()
	child := exec.CommandContext(c.ctx, "claude", append([]string{"--setting-sources", "", "--strict-mcp-config", "--model", grant.Model}, args...)...)
	child.Stdin = os.Stdin
	child.Stdout = w
	child.Stderr = os.Stderr
	child.Env = claudeEnv(os.Environ(), state, home, c.base(), grant.Key, grant.Model, grant.Limit, bare)
	if err := child.Run(); err != nil {
		return fmt.Errorf("Claude Code exited. Inspect Activity and the session before retrying. %w", err)
	}
	return nil
}
