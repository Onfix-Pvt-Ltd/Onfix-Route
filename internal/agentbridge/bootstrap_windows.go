package agentbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errBootstrap = errors.New("could not verify the native turn bridge")

// A public random name selects one local pipe. The OS identifies both peers.
type Bootstrap struct {
	name   string
	cancel context.CancelFunc
	parent chan parentProcess
	once   sync.Once
	done   chan struct{}
}

type parentProcess struct {
	pid    uint32
	handle windows.Handle
}

func (s *Bootstrap) Name() string { return s.name }
func (s *Bootstrap) Close() {
	s.cancel()
	<-s.done
}

// SetParent pins the process object before its suspended primary thread runs.
func (s *Bootstrap) SetParent(pid uint32) {
	s.once.Do(func() {
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			s.cancel()
			return
		}
		select {
		case s.parent <- parentProcess{pid, h}:
		case <-s.done:
			windows.CloseHandle(h)
		}
	})
}

func pipePath(name string) (*uint16, error) {
	if len(name) != 32 {
		return nil, errBootstrap
	}
	data, err := hex.DecodeString(name)
	if err != nil || hex.EncodeToString(data) != name {
		return nil, errBootstrap
	}
	return windows.UTF16PtrFromString(`\\.\pipe\llmr-turn-` + name)
}

func (b *Bridge) Bootstrap(ctx context.Context) (*Bootstrap, error) {
	if ctx.Err() != nil || b.ctx.Err() != nil {
		return nil, errBootstrap
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, errBootstrap
	}
	name := hex.EncodeToString(nonce[:])
	path, _ := pipePath(name)
	pipe, err := windows.CreateNamedPipe(path, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE|windows.FILE_FLAG_OVERLAPPED, windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 256, 256, 0, nil)
	if err != nil {
		return nil, errBootstrap
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Bootstrap{name: name, cancel: cancel, parent: make(chan parentProcess), done: make(chan struct{})}
	stop := context.AfterFunc(b.ctx, cancel)
	go func() {
		defer close(s.done)
		defer windows.CloseHandle(pipe)
		defer stop()
		defer cancel()
		select {
		case parent := <-s.parent:
			defer windows.CloseHandle(parent.handle)
			b.deliver(ctx, pipe, parent)
		case <-ctx.Done():
		}
	}()
	return s, nil
}

// Keep the event and OVERLAPPED alive until Windows has completed the
// operation and any concurrent cancellation callback has returned.
func pipeIO(ctx context.Context, pipe windows.Handle, op func(*windows.Overlapped, *uint32) error) (uint32, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	ov := windows.Overlapped{HEvent: event}
	var n uint32
	err = op(&ov, &n)
	if err != windows.ERROR_IO_PENDING {
		return n, err
	}
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { windows.CancelIoEx(pipe, &ov); close(finished) })
	err = windows.GetOverlappedResult(pipe, &ov, &n, true)
	if !stop() {
		<-finished
	}
	return n, err
}

func imagePath(proc windows.Handle) string {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(proc, windows.PROCESS_NAME_NATIVE, &buf[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

// Compare the kernel-reported native image paths on live process handles.
// The parent handle remains open throughout the turn, preventing PID reuse.
func verifiedPeer(pid uint32, parent *parentProcess) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	self := imagePath(windows.CurrentProcess())
	if self == "" || imagePath(h) != self {
		return false
	}
	if state, err := windows.WaitForSingleObject(h, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return false
	}
	if parent == nil {
		return true
	}
	if state, err := windows.WaitForSingleObject(parent.handle, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return false
	}
	var info windows.PROCESS_BASIC_INFORMATION
	err = windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil)
	return err == nil && info.InheritedFromUniqueProcessId == uintptr(parent.pid)
}

// transfer reads or writes exactly one fixed-length frame.
func transfer(ctx context.Context, pipe windows.Handle, data []byte, write bool) error {
	var pinned runtime.Pinner
	pinned.Pin(&data[0])
	defer pinned.Unpin()
	op := windows.ReadFile
	if write {
		op = windows.WriteFile
	}
	for len(data) > 0 {
		n, err := pipeIO(ctx, pipe, func(ov *windows.Overlapped, n *uint32) error { return op(pipe, data, n, ov) })
		if err != nil || n == 0 || int(n) > len(data) {
			return errBootstrap
		}
		data = data[n:]
	}
	return nil
}

func (b *Bridge) deliver(ctx context.Context, pipe windows.Handle, parent parentProcess) {
	for ctx.Err() == nil {
		_, err := pipeIO(ctx, pipe, func(ov *windows.Overlapped, _ *uint32) error { return windows.ConnectNamedPipe(pipe, ov) })
		if err == windows.ERROR_NO_DATA {
			// A client opened and closed the endpoint before we accepted.
			if windows.DisconnectNamedPipe(pipe) != nil {
				return
			}
			continue
		}
		if err != nil && err != windows.ERROR_PIPE_CONNECTED {
			return
		}
		var pid uint32
		if windows.GetNamedPipeClientProcessId(pipe, &pid) == nil && verifiedPeer(pid, &parent) {
			exchange, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			var frame [128]byte
			copy(frame[:], b.Endpoint()+"\n"+b.Secret())
			if transfer(exchange, pipe, frame[:], true) == nil {
				var receipt [1]byte
				transfer(exchange, pipe, receipt[:], false)
			}
			return
		}
		if windows.DisconnectNamedPipe(pipe) != nil {
			return
		}
	}
}

func ServeChild(ctx context.Context, name string, in io.Reader, out io.Writer) error {
	path, err := pipePath(name)
	if err != nil {
		return errBootstrap
	}
	exchange, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var pipe windows.Handle
	for {
		pipe, err = windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION|windows.FILE_FLAG_OVERLAPPED, 0)
		if err != windows.ERROR_PIPE_BUSY {
			break
		}
		select {
		case <-exchange.Done():
			return errBootstrap
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err != nil {
		return errBootstrap
	}
	creds, err := receive(exchange, pipe)
	windows.CloseHandle(pipe)
	if err != nil {
		return errBootstrap
	}
	endpoint, secret, ok := strings.Cut(creds, "\n")
	if !ok {
		return errBootstrap
	}
	return Serve(ctx, endpoint, secret, in, out)
}

func receive(ctx context.Context, pipe windows.Handle) (string, error) {
	var pid uint32
	if windows.GetNamedPipeServerProcessId(pipe, &pid) != nil || !verifiedPeer(pid, nil) {
		return "", errBootstrap
	}
	var frame [128]byte
	if transfer(ctx, pipe, frame[:], false) != nil || transfer(ctx, pipe, []byte{1}, true) != nil {
		return "", errBootstrap
	}
	return string(bytes.TrimRight(frame[:], "\x00")), nil
}
