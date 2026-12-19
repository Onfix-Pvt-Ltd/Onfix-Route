//go:build !windows

package gateway

import (
	"context"
	"errors"
)

func pickFolder(context.Context) (string, error) {
	return "", errors.New("enter the folder path manually on this platform")
}
