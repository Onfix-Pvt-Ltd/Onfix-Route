//go:build !windows

package codingtools

import "context"

func runEmbedded(context.Context, command, []string, string, []string, NativeIO) error {
	return errEmbedded
}
