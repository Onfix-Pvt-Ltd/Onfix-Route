package chat

import (
	"syscall"
	"time"
	"unsafe"
)

// The Windows Go monotonic clock can stay on the same tick for an entire
// loopback request. QPC distinguishes first content and end-of-stream below
// that tick. Only differences are converted, preserving counter precision.
const Clock = "QueryPerformanceCounter"

var (
	kernel    = syscall.NewLazyDLL("kernel32.dll")
	counter   = kernel.NewProc("QueryPerformanceCounter")
	frequency = query(kernel.NewProc("QueryPerformanceFrequency"))
)

func query(proc *syscall.LazyProc) int64 {
	var value int64
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&value)))
	if ok == 0 {
		panic("Windows performance counter unavailable")
	}
	return value
}

type stamp int64

func startClock() stamp { return stamp(query(counter)) }
func (s stamp) elapsed() time.Duration {
	ticks := query(counter) - int64(s)
	return time.Duration(float64(ticks) * 1e9 / float64(frequency))
}
