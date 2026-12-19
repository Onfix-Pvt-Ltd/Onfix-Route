package chat

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Trace deliberately excludes content. Millisecond values use a monotonic clock.
type Trace struct {
	FirstMS float64 `json:"first_output_ms,omitempty"`
	TotalMS float64 `json:"completion_ms"`
	Input   int     `json:"input_tokens,omitempty"`
	Output  int     `json:"output_tokens,omitempty"`
	Finish  string  `json:"finish,omitempty"`
	Done    bool    `json:"done"`
}

type Result struct {
	Trace
	UsageKnown                       bool `json:"-"`
	HasTool                          bool `json:"-"`
	Text, ToolName, ToolID, ToolArgs string
	Err                              error
}

func Millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// Stopwatch uses the same clock as individual streams, including the
// high-resolution counter for short loopback trials on Windows.
func Stopwatch() func() float64 {
	start := startClock()
	return func() float64 { return Millis(start.elapsed()) }
}

// Run times first nonempty text or complete call arguments. The disconnect
// probe cancels at the first text and waits for Stream to return.
func Run(ctx context.Context, t Transport, body []byte, disconnect bool) Result {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	start := startClock()
	var r Result
	var text, args strings.Builder
	r.Err = t.Stream(ctx, body, func(e Event) error {
		if r.Done {
			return errors.New("data after end of stream")
		}
		if text.Len()+args.Len()+len(e.Text)+len(e.ToolArgs) > 1<<20 || len(r.ToolID)+len(r.ToolName)+len(e.ToolID)+len(e.ToolName) > 4096 {
			return errors.New("output limit exceeded")
		}
		text.WriteString(e.Text)
		args.WriteString(e.ToolArgs)
		r.ToolID += e.ToolID
		r.HasTool = r.HasTool || e.HasTool
		r.ToolName += e.ToolName
		if e.Finish != "" {
			r.Finish = e.Finish
		}
		if e.UsageKnown || e.Input != 0 || e.Output != 0 {
			r.UsageKnown = e.UsageKnown
			r.Input, r.Output = e.Input, e.Output
		}
		if r.FirstMS == 0 && (e.Text != "" || (args.Len() > 0 && e.Finish == "tool_calls")) {
			r.FirstMS = max(0.001, Millis(start.elapsed()))
			if disconnect {
				cancel()
			}
		}
		r.Done = e.Done
		return nil
	})
	r.TotalMS = max(r.FirstMS, Millis(start.elapsed()))
	r.Text, r.ToolArgs = text.String(), args.String()
	return r
}
