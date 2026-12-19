//go:build !windows

package codingtools

import (
	"errors"
	"os/exec"
	"path/filepath"
)

func hideProbe(cmd *exec.Cmd)               {}
func desktopCodex(excluded) string          { return "" }
func canonical(path string) (string, error) { return filepath.EvalSymlinks(path) }
func interactive(command, []string, string, []string) error {
	return errors.New("open the coding tool in your local terminal")
}
