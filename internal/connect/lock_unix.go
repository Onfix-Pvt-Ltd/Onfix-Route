//go:build !windows

package connect

import (
	"errors"
	"os"
	"syscall"
)

func acquireLock(path string) (func(), error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("could not lock restoration journal; retry after other connection operation finishes")
	}
	return func() { f.Close() }, nil
}

// InstallNew publishes a complete file without replacing a concurrent creation.
func InstallNew(from, to string) error {
	return os.Link(from, to)
}
