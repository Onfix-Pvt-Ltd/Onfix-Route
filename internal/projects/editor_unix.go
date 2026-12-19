//go:build unix

package projects

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const editorReadFlags = unix.O_NONBLOCK | unix.O_NOFOLLOW

func editorVisible(info os.FileInfo) bool          { return !isLink(info) }
func editorNamed(*os.File, string) bool            { return true }
func singleLink(_ *os.File, info os.FileInfo) bool { return info.Sys().(*syscall.Stat_t).Nlink == 1 }

func stageDocument(root *os.Root, _ *os.File, temp, name string, info os.FileInfo) (*os.File, error) {
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil || info == nil {
		return f, err
	}
	// Do not silently change ownership when saving via atomic replacement.
	original := info.Sys().(*syscall.Stat_t)
	actual, err := f.Stat()
	if err == nil {
		dst := actual.Sys().(*syscall.Stat_t)
		if dst.Uid != original.Uid || dst.Gid != original.Gid {
			err = f.Chown(int(original.Uid), int(original.Gid))
		}
	}
	if err == nil && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		err = errSave
	}
	if err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = preserveEditorACL(root, name, info, f)
	}
	if err != nil {
		f.Close()
		root.Remove(temp)
		return nil, err
	}
	return f, nil
}

func publishDocument(parent, staged *os.File, temp, name string, replace bool) error {
	fd := int(parent.Fd())
	var st unix.Stat_t
	if err := unix.Fstatat(fd, temp, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	var actual unix.Stat_t
	if err := unix.Fstat(int(staged.Fd()), &actual); err != nil {
		return err
	}
	if st.Dev != actual.Dev || st.Ino != actual.Ino || st.Nlink != 1 {
		return errSave
	}
	if replace {
		return unix.Renameat(fd, temp, fd, name)
	}
	// Linkat publishes a fully written file only when the name is still absent.
	if err := unix.Linkat(fd, temp, fd, name, 0); err != nil {
		return err
	}
	return unix.Unlinkat(fd, temp, 0)
}
