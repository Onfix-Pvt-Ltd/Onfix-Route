package codingtools

import (
	"context"
	"errors"
	"strings"
)

// NativeInput is one terminal write or a size change. The browser never
// supplies a process name, directory, environment, or command-line arguments.
type NativeInput struct {
	Data       string
	Cols, Rows int
}

type NativeIO struct {
	Cols, Rows int
	Spawned    func(uint32)
	Ready      func()
	Output     func([]byte)
	Input      <-chan NativeInput
}

func ValidSize(cols, rows int) bool {
	return cols >= 20 && cols <= 360 && rows >= 5 && rows <= 150
}

var errEmbedded = errors.New("Couldn’t start the embedded coding session. Check your tools and Windows console support.")
var errClosed = errors.New("The coding tool closed unexpectedly. Check your subscription logins before trying again.")

func (p *pairSession) nativeCommand(target, workflow string) (command, []string, error) {
	switch target {
	case "claude":
		args := []string{"--setting-sources", "user", "--permission-mode", "default"}
		if workflow != "" {
			instructions := pairInstruction(workflow)
			if instructions == "" {
				return command{}, nil, errEmbedded
			}
			args = append(args, "--append-system-prompt", instructions)
		}
		return p.claude, args, nil
	case "codex":
		if workflow == "" {
			// Keep ChatGPT as the required login and let Codex handle
			// interactive approvals. Never select a user's API profile.
			return p.codex, []string{"-c", `forced_login_method="chatgpt"`, "-c", `model_provider="openai"`, "--ask-for-approval", "on-request"}, nil
		}
	}
	return command{}, nil, errEmbedded
}

// RunNative rechecks the exact launch environment and both account types.
// These are interactive, locally installed programs, never model transports.
func RunNative(ctx context.Context, dir, target, workflow string, valid func() bool, stream NativeIO) error {
	if !ValidSize(stream.Cols, stream.Rows) {
		return errEmbedded
	}
	p, err := newPair(dir)
	if err != nil {
		return err
	}
	c, args, err := p.nativeCommand(target, workflow)
	if err != nil {
		return err
	}
	s := p.check(ctx)
	if !s.Ready {
		if s.Reason != "" {
			return errors.New(s.Reason)
		}
		return errEmbedded
	}
	if !s.CanLaunch || c.path == "" {
		return errEmbedded
	}
	if reason := billingBlock(p.home, p.project); reason != "" {
		return errors.New(reason)
	}
	if ctx.Err() != nil || !valid() {
		return errors.New("The project or login changed. Review the task again.")
	}
	// The parent may be detached or run under TERM=dumb. The child
	// actually has xterm.js and ConPTY even when the parent has no TTY.
	env := make([]string, 0, len(p.env)+2)
	for _, entry := range p.env {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "TERM") && !strings.EqualFold(key, "COLORTERM") {
			env = append(env, entry)
		}
	}
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	return runEmbedded(ctx, c, args, p.project, env, stream)
}
