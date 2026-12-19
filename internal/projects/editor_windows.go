package projects

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const editorReadFlags = 0

func editorVisible(info os.FileInfo) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && !isLink(info) && attr.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) == 0
}

// Validate the actual long filename. DOS short aliases can otherwise bypass
// the sensitive-name filter even when no symlink or junction is present.
func editorNamed(f *os.File, name string) bool {
	buf := make([]uint16, 512)
	h := windows.Handle(f.Fd())
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err == nil && int(n) >= len(buf) {
		buf = make([]uint16, n+1)
		n, err = windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	}
	return err == nil && int(n) < len(buf) && strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:n])), name)
}

func singleLink(f *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}

func stageDocument(root *os.Root, parent *os.File, temp, name string, info os.FileInfo) (*os.File, error) {
	obj, err := windows.NewNTUnicodeString(temp)
	if err != nil {
		return nil, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(parent.Fd()), ObjectName: obj}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	const security = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	if info != nil {
		// A replacement inherits the existing file's owner, group and DACL.
		f, err := openEditorFile(root, name, info)
		if err != nil {
			return nil, err
		}
		attrs.SecurityDescriptor, err = windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, security)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	var h windows.Handle
	err = windows.NtCreateFile(&h, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE|windows.DELETE, &attrs, &windows.IO_STATUS_BLOCK{}, nil,
		windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), temp)
	if attrs.SecurityDescriptor != nil {
		sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, security)
		if err != nil || strings.Replace(sd.String(), "D:AI", "D:", 1) != strings.Replace(attrs.SecurityDescriptor.String(), "D:AI", "D:", 1) {
			f.Close()
			root.Remove(temp)
			return nil, errSave
		}
	}
	return f, nil
}

// With a bare filename and a null RootDirectory, FileRenameInformation renames
// in the source handle's own directory. The staging handle denies share-delete.
func publishDocument(_, staged *os.File, _, name string, replace bool) error {
	type renameInfo struct {
		Replace    uint32
		Directory  windows.Handle
		NameLength uint32
		Name       [1]uint16
	}
	units, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	units = units[:len(units)-1]
	buf := make([]byte, int(unsafe.Offsetof(renameInfo{}.Name))+2*len(units))
	hdr := (*renameInfo)(unsafe.Pointer(&buf[0]))
	if replace {
		hdr.Replace = 1
	}
	hdr.Directory = 0
	hdr.NameLength = uint32(2 * len(units))
	copy(unsafe.Slice(&hdr.Name[0], len(units)), units)
	return windows.NtSetInformationFile(windows.Handle(staged.Fd()), &windows.IO_STATUS_BLOCK{}, &buf[0], uint32(len(buf)), windows.FileRenameInformation)
}
