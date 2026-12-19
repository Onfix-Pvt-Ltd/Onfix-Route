package terminal

import (
	"context"
	"os/exec"
	"time"
)

// RunProgram gives an already resolved executable the same process-tree
// lifetime as an editor command. No shell is involved. WaitDelay also
// bounds pipe cleanup if a descendant holds an inherited output handle.
func RunProgram(ctx context.Context, cmd *exec.Cmd) error {
	return RunProgramStarted(ctx, cmd, nil)
}

// RunProgramStarted signals readiness only after the child was launched
// under process-tree supervision.
func RunProgramStarted(ctx context.Context, cmd *exec.Cmd, started func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd.WaitDelay = time.Second
	kill, err := start(cmd)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if started != nil {
		started()
	}
	select {
	case err := <-done:
		kill()
		return err
	case <-ctx.Done():
		kill()
		<-done
		return ctx.Err()
	}
}
