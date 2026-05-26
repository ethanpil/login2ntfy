package config

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	modCrypt32              = syscall.NewLazyDLL("crypt32.dll")
	modKernel32             = syscall.NewLazyDLL("kernel32.dll")
	procCryptProtectData    = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData  = modCrypt32.NewProc("CryptUnprotectData")
	procLocalFree           = modKernel32.NewProc("LocalFree")
)

// dataBlob mirrors DATA_BLOB from wincrypt.h.
type dataBlob struct {
	cbData uint32
	pbData *byte
}

func newBlob(b []byte) *dataBlob {
	if len(b) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{cbData: uint32(len(b)), pbData: &b[0]}
}

func (b *dataBlob) bytes() []byte {
	if b.cbData == 0 || b.pbData == nil {
		return nil
	}
	out := make([]byte, b.cbData)
	src := unsafe.Slice(b.pbData, int(b.cbData))
	copy(out, src)
	return out
}

// Protect wraps CryptProtectData. The returned bytes are an opaque blob safe
// to persist in the registry under the current user's account.
func Protect(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, nil
	}
	in := newBlob(plain)
	var out dataBlob
	r1, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(in)),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&out)),
	)
	if r1 == 0 {
		if err == nil || err == syscall.Errno(0) {
			return nil, errors.New("CryptProtectData failed")
		}
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return out.bytes(), nil
}

// Unprotect wraps CryptUnprotectData. Returns the original plaintext.
func Unprotect(cipher []byte) ([]byte, error) {
	if len(cipher) == 0 {
		return nil, nil
	}
	in := newBlob(cipher)
	var out dataBlob
	r1, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(in)),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&out)),
	)
	if r1 == 0 {
		if err == nil || err == syscall.Errno(0) {
			return nil, errors.New("CryptUnprotectData failed")
		}
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return out.bytes(), nil
}
