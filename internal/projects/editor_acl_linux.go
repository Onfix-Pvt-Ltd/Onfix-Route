package projects

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// An atomic replacement creates a new inode. Explicitly restore its POSIX
// access ACL, including the absence of an ACL inherited from the directory.
func preserveEditorACL(root *os.Root, name string, info os.FileInfo, dest *os.File) error {
	source, err := openEditorFile(root, name, info)
	if err != nil {
		return err
	}
	defer source.Close()
	const attr = "system.posix_acl_access"
	fd := int(source.Fd())
	size, err := unix.Fgetxattr(fd, attr, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if errors.Is(err, unix.ENODATA) {
		err = unix.Fremovexattr(int(dest.Fd()), attr)
		if errors.Is(err, unix.ENODATA) {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	if size <= 0 || size > 65536 {
		return errSave
	}
	data := make([]byte, size)
	n, err := unix.Fgetxattr(fd, attr, data)
	if err != nil {
		return err
	}
	return unix.Fsetxattr(int(dest.Fd()), attr, data[:n], 0)
}
