// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Certificate properties (wincrypt.h). A private key is linked when the key's container, an opened legacy
// key or an opened CNG key is set (as WinCertificate checks).
const (
	propKeyProvInfo   = 2
	propKeyContext    = 5
	propFriendlyName  = 11
	propArchived      = 19
	propNCryptKeyHndl = 78
)

var procGetProperty = windows.NewLazySystemDLL("crypt32.dll").NewProc("CertGetCertificateContextProperty")

// property returns the bytes of property id of c, and whether c has it.
func property(c *windows.CertContext, id uint32) ([]byte, bool) {
	var size uint32
	if r, _, _ := procGetProperty.Call(uintptr(unsafe.Pointer(c)), uintptr(id), 0, uintptr(unsafe.Pointer(&size))); r == 0 {
		return nil, false
	}
	if size == 0 {
		return nil, true
	}
	b := make([]byte, size)
	if r, _, _ := procGetProperty.Call(uintptr(unsafe.Pointer(c)), uintptr(id), uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return nil, true
	}
	return b[:size], true
}

func has(c *windows.CertContext, id uint32) bool { _, ok := property(c, id); return ok }

type winSystem struct{}

func newSystem() system { return winSystem{} }

// Read opens the store read-only, archived certificates included, so it needs no administrator rights.
func (winSystem) Read(location, name string) ([]stored, error) {
	flags := uint32(windows.CERT_SYSTEM_STORE_CURRENT_USER)
	if location == "LocalMachine" {
		flags = windows.CERT_SYSTEM_STORE_LOCAL_MACHINE
	}
	flags |= windows.CERT_STORE_READONLY_FLAG | windows.CERT_STORE_OPEN_EXISTING_FLAG | windows.CERT_STORE_ENUM_ARCHIVED_FLAG
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0, flags, uintptr(unsafe.Pointer(n)))
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		// A store such as WebHosting exists only once something made it (as WinCertificate reads it).
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf(`open the store %s\%s: %w`, location, name, err)
	}
	defer windows.CertCloseStore(h, 0)
	var out []stored
	var c *windows.CertContext
	for {
		// Each call frees the context it was given; the end of the store is CRYPT_E_NOT_FOUND or ERROR_NO_MORE_FILES.
		if c, err = windows.CertEnumCertificatesInStore(h, c); err != nil {
			break
		}
		s := stored{DER: bytes.Clone(unsafe.Slice(c.EncodedCert, c.Length)), Archive: has(c, propArchived),
			HasPrivateKey: has(c, propKeyProvInfo) || has(c, propKeyContext) || has(c, propNCryptKeyHndl)}
		if b, ok := property(c, propFriendlyName); ok && len(b) >= 2 {
			s.FriendlyName = windows.UTF16PtrToString((*uint16)(unsafe.Pointer(&b[0])))
		}
		out = append(out, s)
	}
	if !errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) && !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf(`read the store %s\%s: %w`, location, name, err)
	}
	return out, nil
}
