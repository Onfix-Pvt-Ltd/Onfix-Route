package connect

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func acquireLock(path string) (func(), error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	var offset syscall.Overlapped
	const exclusive = 2
	const failImmediately = 1
	ok, _, _ := lockFileEx.Call(f.Fd(), exclusive|failImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	if ok == 0 {
		f.Close()
		return nil, errors.New("could not lock restoration journal; retry after other connection operation finishes")
	}
	// Windows releases file locks when the handle closes or process exits.
	return func() { f.Close() }, nil
}

// InstallNew publishes a complete file without replacing a concurrent creation.
func InstallNew(from, to string) error {
	fromPtr, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	toPtr, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// MoveFile fails if the destination exists. Both names share a directory.
	return syscall.MoveFile(fromPtr, toPtr)
}
