package codingtools

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"llmr.local/internal/terminal"
)

// This diagnostic only asks the installed CLIs about login state and
// supported flags. It never submits a prompt or prints CLI output.
func TestInstalledLoopSetup(t *testing.T) {
	if os.Getenv("LLMR_LOOP_SMOKE") != "1" {
		t.Skip("set LLMR_LOOP_SMOKE=1 for subscription and CLI flag checks")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	p, err := newPair(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := p.inspect(ctx, false)
	if !s.Ready || !s.CanLaunch {
		t.Fatal(s.Reason)
	}
	for _, name := range []string{"claude", "codex"} {
		c, args, err := p.turnCommand(name, true)
		if err != nil {
			t.Fatal(err)
		}
		help := []string{"--help"}
		if name == "codex" {
			help = []string{"exec", "--help"}
		}
		cmd := exec.Command(c.path, c.args(help)...)
		cmd.Env, cmd.Dir = p.env, p.project
		var out turnOutput
		cmd.Stdout = &out
		if err := terminal.RunProgram(ctx, cmd); err != nil || out.overflow {
			t.Fatal(name, "couldn't read CLI capabilities")
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "--") && !strings.Contains(out.buf.String(), arg) {
				t.Error(name, "missing", arg)
			}
		}
		t.Log(name, "subscription detected and help checked without generation")
	}
}
