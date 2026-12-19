// Package chat contains the minimal common contract for the week-one experiments.
package chat

import "context"

// Event is an incremental delta, never a cumulative transcript. Done denotes a
// clean end of stream. An empty event (e.g. only role) is not useful output.
type Event struct {
	Text, ToolName, ToolArgs, ToolID, Finish string
	Input, Output                            int
	UsageKnown                               bool
	HasTool                                  bool
	Done                                     bool
}

type Transport interface {
	Stream(ctx context.Context, body []byte, emit func(Event) error) error
	Close()
}
