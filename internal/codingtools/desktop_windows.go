package codingtools

import (
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Explorer doesn't inherit the Codex desktop app's private PATH. Ask Windows
// for the current user's registered OpenAI package, without guessing its
// version or scanning installation directories. Never search for other apps.
func desktopCodex(exclude excluded) string {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	find := kernel.NewProc("GetPackagesByPackageFamily")
	locate := kernel.NewProc("GetPackagePathByFullName")
	if find.Find() != nil || locate.Find() != nil {
		return ""
	}
	family, _ := windows.UTF16PtrFromString("OpenAI.Codex_2p2nqsd0c76g0")
	var count, size uint32
	rc, _, _ := find.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&size)), 0)
	if rc != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || count == 0 || count > 32 || size == 0 || size > 32768 {
		return ""
	}
	names := make([]*uint16, count)
	buffer := make([]uint16, size)
	rc, _, _ = find.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&names[0])), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if rc != 0 {
		return ""
	}
	defer runtime.KeepAlive(buffer)
	for _, name := range names[:count] {
		var length uint32
		rc, _, _ = locate.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&length)), 0)
		if rc != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || length == 0 || length > 32768 {
			continue
		}
		path := make([]uint16, length)
		rc, _, _ = locate.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&length)), uintptr(unsafe.Pointer(&path[0])))
		if rc != 0 {
			continue
		}
		root := windows.UTF16ToString(path)
		if !filepath.IsAbs(root) {
			continue
		}
		if exe := executable(filepath.Join(root, "app", "resources", "codex.exe"), exclude); exe != "" {
			return exe
		}
	}
	return ""
}
