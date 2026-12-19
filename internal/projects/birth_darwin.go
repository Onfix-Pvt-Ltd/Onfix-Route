package projects

import (
	"fmt"
	"os"
	"syscall"
)

func birth(f *os.File) string {
	fi, e := f.Stat()
	if e != nil {
		return ""
	}
	t := fi.Sys().(*syscall.Stat_t).Birthtimespec
	return fmt.Sprintf("%x-%x", t.Sec, t.Nsec)
}
