package projects

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func birth(f *os.File) string {
	var st unix.Statx_t
	if unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &st) == nil && st.Mask&unix.STATX_BTIME != 0 {
		return fmt.Sprintf("%x-%x", st.Btime.Sec, st.Btime.Nsec)
	}
	return ""
}
