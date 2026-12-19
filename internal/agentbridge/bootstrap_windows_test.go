package agentbridge

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// This helper runs in a real child process so the pipe peer's image and
// parent come from Windows. Only the public pipe selector reaches its argv.
func TestBootstrapChild(t *testing.T) {
	if len(os.Args) < 3 {
		return
	}
	mode := os.Args[len(os.Args)-2]
	if mode == "--expect-denied" {
		// Exercise the server's gate independently of ServeChild's own
		// server-image check. A rejected client receives zero frame bytes.
		path, err := pipePath(os.Args[len(os.Args)-1])
		if err != nil {
			t.Fatal(err)
		}
		pipe, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err != nil {
			t.Fatal("could not connect negative control")
		}
		defer windows.CloseHandle(pipe)
		var frame [128]byte
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		n, err := pipeIO(ctx, pipe, func(ov *windows.Overlapped, n *uint32) error { return windows.ReadFile(pipe, frame[:], n, ov) })
		if n != 0 || err == nil || ctx.Err() != nil {
			t.Fatal("negative control was not rejected")
		}
		return
	}
	if mode != "--bootstrap-child" {
		return
	}
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"offline","version":"1"},"capabilities":{}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_task","arguments":{}}}`
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	err := ServeChild(ctx, os.Args[len(os.Args)-1], strings.NewReader(input), &out)
	if err != nil || !strings.Contains(out.String(), "Review the selected change.") {
		t.Fatal("child did not receive the assignment")
	}
}

func TestBootstrapPeers(t *testing.T) {
	b := openTurn(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other.exe")
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, data, 0700); err != nil {
		t.Fatal(err)
	}
	boot, err := b.Bootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close()
	boot.SetParent(uint32(os.Getpid()))
	run := func(bin, name, mode string) error {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, bin, "-test.run=^TestBootstrapChild$", "--", mode, name).Run()
	}
	if err := run(other, boot.Name(), "--expect-denied"); err != nil {
		t.Fatal("different executable did not get a clean rejection")
	}
	select {
	case <-b.PickedUp():
		t.Fatal("unverified pickup")
	default:
	}
	if err := run(exe, boot.Name(), "--bootstrap-child"); err != nil {
		t.Fatal("verified child failed", err)
	}
	if err := run(exe, boot.Name(), "--bootstrap-child"); err == nil {
		t.Fatal("reused credential bootstrap")
	}
	boot.Close()

	otherParent, err := b.Bootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer otherParent.Close()
	otherParent.SetParent(uint32(os.Getppid()))
	if err := run(exe, otherParent.Name(), "--expect-denied"); err != nil {
		t.Fatal("wrong direct parent did not get a clean rejection")
	}
}

func TestBootstrapClose(t *testing.T) {
	b := openTurn(t)
	s, err := b.Bootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.SetParent(uint32(os.Getpid()))
	b.Close()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("pipe did not close with turn")
	}
	s.Close()
	for _, bad := range []string{"", strings.Repeat("a", 31), strings.Repeat("A", 32), `\\other\pipe\something`} {
		if ServeChild(t.Context(), bad, strings.NewReader(""), io.Discard) == nil {
			t.Fatal("accepted invalid pipe name")
		}
	}
}
