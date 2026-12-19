//go:build windows

package codingtools

import (
	"errors"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hideProbe(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

// WindowsApps grants access to files below some directories it disallows
// listing. Resolve the final object through one handle instead of walking
// every parent component.
func canonical(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 260)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			final := windows.UTF16ToString(buf[:n])
			if tail, ok := strings.CutPrefix(final, `\\?\UNC\`); ok {
				return `\\` + tail, nil
			}
			if len(final) >= 7 && final[5] == ':' {
				final = strings.TrimPrefix(final, `\\?\`)
			}
			return final, nil
		}
		buf = make([]uint16, n+1)
	}
}

// Give the CLI its own visible console and let Windows initialize its console
// handles. os/exec would explicitly redirect unset handles to the null device.
func interactive(c command, args []string, dir string, env []string) error {
	app, err := windows.UTF16PtrFromString(c.path)
	if err != nil {
		return errors.New("invalid coding tool path")
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{c.path}, c.args(args)...)))
	if err != nil {
		return errors.New("invalid coding tool command")
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return errors.New("invalid working directory")
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	err = windows.CreateProcess(app, line, nil, nil, false, windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT, &block[0], cwd, &si, &pi)
	if err != nil {
		return errors.New("could not open a terminal for the coding tool")
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}
