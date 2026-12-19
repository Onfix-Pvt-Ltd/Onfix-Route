//go:build !windows

package terminal

import (
	"os/exec"
	"syscall"
)

func shell(script string) (*exec.Cmd, error) {
	cmd := exec.Command("/bin/sh", "-c", script)
	return cmd, nil
}

func start(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}
