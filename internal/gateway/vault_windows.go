//go:build windows

package gateway

import (
	"errors"
	"golang.org/x/sys/windows"
	"runtime"
	"unsafe"
)

const vaultSupported = true

// User scope (never machine scope). Optional entropy binds an encrypted blob
// to this LLMR profile, provider and connection. No prompt or plaintext fallback.
func protectAccount(raw, entropy []byte) ([]byte, error)   { return cryptAccount(raw, entropy, true) }
func unprotectAccount(raw, entropy []byte) ([]byte, error) { return cryptAccount(raw, entropy, false) }
func cryptAccount(raw, entropy []byte, encrypt bool) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 1<<20 || len(entropy) == 0 {
		return nil, errors.New("invalid credential record")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	salt := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	runtime.KeepAlive(raw)
	runtime.KeepAlive(entropy)
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	bytes := unsafe.Slice(out.Data, out.Size)
	defer clear(bytes)
	return append([]byte(nil), bytes...), nil
}
