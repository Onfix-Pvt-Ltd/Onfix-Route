package projects

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func localPath(path string) bool {
	path = filepath.FromSlash(path)
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' || strings.ContainsAny(path[2:], ":<>\"|?*") {
		return false
	}
	for _, part := range strings.Split(path[2:], "\\") {
		if part != "" && (!filepath.IsLocal(part) || part == "." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return false
		}
	}
	root, e := windows.UTF16PtrFromString(vol + "\\")
	if e != nil {
		return false
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK, windows.DRIVE_CDROM:
		return true
	}
	return false
}

func isLink(i os.FileInfo) bool {
	data, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return i.Mode()&os.ModeSymlink != 0 || ok && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func fileIdentity(f *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	e := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	if e != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", errFolder
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.HighDateTime, info.CreationTime.LowDateTime), nil
}
