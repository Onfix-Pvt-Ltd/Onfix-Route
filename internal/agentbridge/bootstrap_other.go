//go:build !windows

package agentbridge

import (
	"context"
	"errors"
	"io"
)

type Bootstrap struct{}

var errBootstrap = errors.New("native turn bootstrap requires Windows")

func (*Bridge) Bootstrap(context.Context) (*Bootstrap, error)        { return nil, errBootstrap }
func (*Bootstrap) Name() string                                      { return "" }
func (*Bootstrap) SetParent(uint32)                                  {}
func (*Bootstrap) Close()                                            {}
func ServeChild(context.Context, string, io.Reader, io.Writer) error { return errBootstrap }
