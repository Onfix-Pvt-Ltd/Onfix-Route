//go:build !windows

package gateway

import "errors"

const vaultSupported = false

func protectAccount([]byte, []byte) ([]byte, error) {
	return nil, errors.New("protected storage unavailable")
}
func unprotectAccount([]byte, []byte) ([]byte, error) {
	return nil, errors.New("protected storage unavailable")
}
