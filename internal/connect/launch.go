package connect

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// LaunchCommand returns the literal shell command for a built-in agent.
func LaunchCommand(dir, agent string) string {
	exe, err := os.Executable()
	if err != nil || strings.Contains(filepath.Base(exe), ".test") {
		return "llmr " + agent + " run"
	}
	abs, err := filepath.Abs(dir)
	if err != nil || strings.ContainsAny(exe+abs, "\r\n") {
		return ""
	}
	prefix := ""
	escape := "'\"'\"'"
	if runtime.GOOS == "windows" {
		prefix = "& "
		escape = "''"
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", escape) + "'" }
	command := prefix + quote(exe) + " " + agent + " run"
	if home, err := os.UserConfigDir(); err != nil || abs != filepath.Join(home, "LLMR") {
		command += " -dir " + quote(abs)
	}
	return command
}
