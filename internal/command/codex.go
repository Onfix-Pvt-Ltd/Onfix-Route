package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"llmr.local/internal/codex"
	"llmr.local/internal/gateway"
)

const codexHelp = `Use Codex with a separate llmr profile

  llmr codex status                 Show readiness and profile location
  llmr codex connect                Preview only, no requests to your provider
  llmr codex connect -apply         Verify two streamed turns and install
  llmr codex check                  Repeat the two-turn check
  llmr codex run                    Open Codex for this project
  llmr codex run -- exec "TASK"     Run a single task
  llmr codex run -- exec resume --last "TASK"
  llmr codex disconnect             Remove the unchanged named profile

Use -dir PATH before -- to select gateway state. Checks can incur charges.
`

func (c client) checkCodex(action, id string, w io.Writer) error {
	var result any
	if err := c.call("codex/"+action, map[string]string{"id": id}, &result); err != nil {
		return err
	}
	switch action {
	case "connect":
		fmt.Fprintln(w, "Tool loop verified. Start with llmr codex run in your project.")
	case "disconnect":
		fmt.Fprintln(w, "Disconnected. The default Codex configuration is unchanged.")
	default:
		fmt.Fprintln(w, "Responses streaming, function call and matching tool output verified.")
	}
	return nil
}

func (c client) codex(sub string, apply bool, args []string, w io.Writer) error {
	var s gateway.State
	if err := c.call("state", nil, &s); err != nil {
		return err
	}
	p := s.Codex
	switch sub {
	case "status", "connect":
		fmt.Fprintf(w, "Codex CLI installed  %t\nProfile  %s\nConnected  %t\n%s\n", p.Installed, p.Profile, p.Connected, p.Message)
		for _, m := range s.Models {
			if m.ID == s.Pinned {
				fmt.Fprintf(w, "auto  →  %s  ·  %s  %s\n", m.Label, m.Protocol, m.BaseURL)
			}
		}
		if sub == "status" {
			return nil
		}
		fmt.Fprintf(w, "Named profile llmr  →  %s\nThe default profile stays unchanged. LLMR_CODEX_KEY is supplied at launch.\n", s.Base)
		if !apply {
			fmt.Fprintln(w, "Preview only. Add -apply to send two streamed checks of up to 128 tokens each. Provider charges may apply.")
			return nil
		}
		return c.checkCodex(sub, s.Pinned, w)
	case "check", "disconnect":
		return c.checkCodex(sub, s.Pinned, w)
	case "run":
		if !p.Installed || p.Conflict || !p.Ready || p.Connected && !p.Current {
			return errors.New(p.Message)
		}
		if !p.Connected {
			return errors.New("run llmr codex connect -apply first")
		}
		if p.Profile != codex.Path() {
			return errors.New("CODEX_HOME differs from the running gateway. Use the same Codex home in both terminals")
		}
		for _, arg := range args {
			if arg == "--" {
				break
			}
			option, _, _ := strings.Cut(arg, "=")
			switch option {
			case "--profile", "--model", "--config", "--oss", "--local-provider", "--remote", "--remote-auth-token-env":
				return errors.New("the llmr profile controls model and provider settings. Choose the connection in LLMR")
			}
			if strings.HasPrefix(arg, "-c") || strings.HasPrefix(arg, "-p") || strings.HasPrefix(arg, "-m") {
				return errors.New("use the llmr profile without extra provider, model or profile overrides")
			}
		}
		var secret struct{ Key string }
		if err := c.call("codex/launch", map[string]string{"id": s.Pinned}, &secret); err != nil {
			return err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), 2*time.Second)
			defer cancel()
			c.ctx = cleanup
			var out any
			_ = c.call("codex/release", map[string]string{"key": secret.Key}, &out)
		}()
		child := exec.CommandContext(c.ctx, "codex", append([]string{"-p", "llmr"}, args...)...)
		child.Stdin = os.Stdin
		child.Stdout, child.Stderr = w, w
		if w == os.Stdout {
			child.Stderr = os.Stderr
		}
		child.Env = append(os.Environ(), "LLMR_CODEX_KEY="+secret.Key)
		if err := child.Run(); err != nil {
			return fmt.Errorf("Codex exited. Check Activity and the session before resuming. %w", err)
		}
		return nil
	default:
		return errors.New("use llmr codex -h for connection and launch commands")
	}
}
