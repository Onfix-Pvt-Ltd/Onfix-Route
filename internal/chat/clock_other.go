//go:build !windows

package chat

import "time"

const Clock = "Go monotonic"

type stamp struct{ start time.Time }

func startClock() stamp                { return stamp{time.Now()} }
func (s stamp) elapsed() time.Duration { return time.Since(s.start) }
