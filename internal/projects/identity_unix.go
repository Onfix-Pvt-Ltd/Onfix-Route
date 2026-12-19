//go:build unix

package projects

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

func localPath(path string) bool { return !strings.HasPrefix(path, "//") }
func isLink(i os.FileInfo) bool  { return i.Mode()&os.ModeSymlink != 0 }
func fileIdentity(f *os.File) (string, error) {
	i, e := f.Stat()
	if e != nil || !i.IsDir() {
		return "", errFolder
	}
	stat := i.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x-%x-%s", stat.Dev, stat.Ino, birth(f)), nil
}
