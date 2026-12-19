package codingtools

import (
	"context"
	"io"
	"os"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Attach the installed CLI to an in-memory Windows pseudoconsole. Place the
// suspended process in a kill-on-close job before allowing it to run so that
// a cancelled session cannot leave tools or delegated work behind.
func runEmbedded(ctx context.Context, c command, args []string, dir string, env []string, stream NativeIO) error {
	if windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find() != nil {
		return errEmbedded
	}
	app, err := windows.UTF16PtrFromString(c.path)
	if err != nil {
		return errEmbedded
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{c.path}, c.args(args)...)))
	if err != nil {
		return errEmbedded
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return errEmbedded
	}
	env = append([]string(nil), env...)
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))

	childIn, writer, err := os.Pipe()
	if err != nil {
		return errEmbedded
	}
	defer writer.Close()
	defer childIn.Close()
	reader, childOut, err := os.Pipe()
	if err != nil {
		return errEmbedded
	}
	defer reader.Close()
	defer childOut.Close()
	var pc windows.Handle
	size := windows.Coord{X: int16(stream.Cols), Y: int16(stream.Rows)}
	if windows.CreatePseudoConsole(size, windows.Handle(childIn.Fd()), windows.Handle(childOut.Fd()), 0, &pc) != nil {
		return errEmbedded
	}
	childIn.Close()
	childOut.Close()

	// Closing a pseudoconsole may synchronously flush its final output.
	// Always drain it on an independent goroutine, including startup errors.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		b := make([]byte, 16<<10)
		for {
			n, err := reader.Read(b)
			if n > 0 && ctx.Err() == nil {
				stream.Output(append([]byte(nil), b[:n]...))
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() { windows.ClosePseudoConsole(pc); <-drained }()
	attr, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return errEmbedded
	}
	defer attr.Delete()
	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE expects the opaque HPCON value
	// itself. It is not a pointer to a handle.
	if attr.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&pc)), unsafe.Sizeof(pc)) != nil {
		return errEmbedded
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return errEmbedded
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return errEmbedded
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	// Explicit null standard handles prevent Windows from copying the
	// gateway's redirected stdin/stdout into the pseudoconsole process.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.ProcThreadAttributeList = attr.List()
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	if ctx.Err() != nil || windows.CreateProcess(app, line, nil, nil, false, flags, &block[0], cwd, &si.StartupInfo, &pi) != nil {
		return errEmbedded
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if windows.AssignProcessToJobObject(job, pi.Process) != nil {
		windows.TerminateProcess(pi.Process, 1)
		return errEmbedded
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Publish the job's root PID before any descendant can launch. The
	// turn bridge uses it to restrict the named-pipe bootstrap to this job.
	if stream.Spawned != nil {
		stream.Spawned(pi.ProcessId)
	}
	if _, err = windows.ResumeThread(pi.Thread); err != nil {
		return errEmbedded
	}
	stream.Ready()

	// Keep writes independent of reads and cancellation. ClosePseudoConsole
	// closes the read end of the input pipe if a write is blocked on exit.
	exited := make(chan struct{})
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		close(exited)
	}()
	stop := make(chan struct{})
	defer close(stop)
	writes := make(chan string, 16)
	failed := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case data := <-writes:
				if _, err := io.WriteString(writer, data); err != nil {
					close(failed)
					return
				}
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			windows.TerminateJobObject(job, 1)
			<-exited
			return ctx.Err()
		case <-failed:
			windows.TerminateJobObject(job, 1)
			<-exited
			return errClosed
		case <-exited:
			var code uint32
			if windows.GetExitCodeProcess(pi.Process, &code) != nil || code != 0 {
				return errClosed
			}
			return nil
		case in := <-stream.Input:
			if in.Data != "" {
				select {
				case writes <- in.Data:
				default:
					windows.TerminateJobObject(job, 1)
					<-exited
					return errClosed
				}
			} else if ValidSize(in.Cols, in.Rows) {
				windows.ResizePseudoConsole(pc, windows.Coord{X: int16(in.Cols), Y: int16(in.Rows)})
			}
		}
	}
}
