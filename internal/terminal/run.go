// Package terminal runs one approved script as the current OS user. A project
// working directory and an environment allowlist are not an OS sandbox.
package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const maxCommand = 8 << 10
const maxOutput = 128 << 10

type Result struct {
	ExitCode  int    `json:"exit_code"`
	State     string `json:"state"`
	Detail    string `json:"detail"`
	Truncated bool   `json:"truncated"`
}

func Validate(command string) error {
	switch {
	case len(command) > maxCommand:
		return errors.New("command exceeds 8 KiB")
	case strings.TrimSpace(command) == "":
		return errors.New("command is empty")
	case !utf8.ValidString(command) || strings.IndexByte(command, 0) >= 0:
		return errors.New("command must be UTF-8 text without NUL bytes")
	}
	return nil
}

// Run combines stdout and stderr. The callback must return promptly. The
// caller is responsible for checking project access and exact script approval.
func Run(ctx context.Context, dir, command string, emit func(string)) Result {
	r := Result{ExitCode: -1, State: "failed"}
	if err := Validate(command); err != nil {
		r.Detail = err.Error()
		return r
	}
	if !filepath.IsAbs(dir) {
		r.Detail = "An absolute project directory is required."
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if ctx.Err() != nil {
		return stopped(ctx.Err())
	}
	cmd, err := shell(command)
	if err != nil {
		r.Detail = "The system shell is unavailable."
		return r
	}
	cmd.Dir = dir
	cmd.Env = environment()
	reader, writer, err := os.Pipe()
	if err != nil {
		r.Detail = "Could not open the output stream."
		return r
	}
	defer reader.Close()
	cmd.Stdout = writer
	cmd.Stderr = writer
	killTree, err := start(cmd)
	writer.Close()
	if err != nil {
		r.Detail = "Could not start the project shell."
		return r
	}
	streamed := make(chan bool, 1)
	go func() { streamed <- streamOutput(reader, emit) }()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err = <-exited:
		killTree()
		if cmd.ProcessState != nil {
			r.ExitCode = cmd.ProcessState.ExitCode()
		}
		if err == nil {
			r.State = "completed"
		} else {
			r.Detail = fmt.Sprintf("Shell exited with code %d.", r.ExitCode)
		}
	case <-ctx.Done():
		killTree()
		<-exited
		r = stopped(ctx.Err())
	}
	// A deliberately detached POSIX descendant may retain the pipe.
	select {
	case r.Truncated = <-streamed:
	case <-time.After(time.Second):
		reader.Close()
		<-streamed
		r.Truncated = true
	}
	return r
}

func stopped(err error) Result {
	if errors.Is(err, context.DeadlineExceeded) {
		return Result{ExitCode: -1, State: "timeout", Detail: "Command timed out."}
	}
	return Result{ExitCode: -1, State: "cancelled", Detail: "Command cancelled."}
}

func environment() []string {
	// Start empty so provider tokens, agent sockets, profile selectors, and
	// variables that can inject shell startup commands are excluded by default.
	env := []string{}
	for _, key := range []string{"PATH", "PATHEXT", "SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR", "LANG", "LC_ALL", "TERM", "GOCACHE", "GOROOT", "GOPATH", "JAVA_HOME"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}
