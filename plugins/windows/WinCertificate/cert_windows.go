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

var sys system = winSystem{}

const encoding = windows.X509_ASN_ENCODING | windows.PKCS_7_ASN_ENCODING

// Certificate properties that show a private key is linked: the key's container, an opened legacy
// key, or an opened CNG key (what a pfx decoded without persisting its keys has).
const (
	propKeyProvInfo   = 2
	propKeyContext    = 5
	propNCryptKeyHndl = 78
)

var procGetProperty = windows.NewLazySystemDLL("crypt32.dll").NewProc("CertGetCertificateContextProperty")

func hasProperty(c *windows.CertContext, id uint32) bool {
	var size uint32
	r, _, _ := procGetProperty.Call(uintptr(unsafe.Pointer(c)), uintptr(id), 0, uintptr(unsafe.Pointer(&size)))
	return r != 0
}

func hasKey(c *windows.CertContext) bool {
	return hasProperty(c, propKeyProvInfo) || hasProperty(c, propKeyContext) || hasProperty(c, propNCryptKeyHndl)
}

type winSystem struct{}

// importPFX decodes a pfx into a memory store. A pfx made without a password may need an empty
// password or none at all, so an empty one is tried both ways.
func importPFX(data []byte, password string, flags uint32) (windows.Handle, error) {
	blob := windows.CryptDataBlob{Size: uint32(len(data)), Data: &data[0]}
	pw, err := windows.UTF16FromString(password)
	if err != nil {
		return 0, errors.New("the input password holds a NUL character")
	}
	defer clear(pw)
	h, err := windows.PFXImportCertStore(&blob, &pw[0], flags)
	if err != nil && password == "" {
		h, err = windows.PFXImportCertStore(&blob, nil, flags)
	}
	switch {
	case err == nil:
		return h, nil
	case errors.Is(err, windows.ERROR_INVALID_PASSWORD):
		return 0, errors.New("the input password does not open the pfx file given in path")
	}
	return 0, fmt.Errorf("the input path does not hold a pfx file Windows can read: %w", err)
}

func (winSystem) ReadPFX(data []byte, password string) ([]pfxCert, error) {
	h, err := importPFX(data, password, windows.PKCS12_NO_PERSIST_KEY)
	if err != nil {
		return nil, err
	}
	defer windows.CertCloseStore(h, 0)
	var out []pfxCert
	var c *windows.CertContext
	for {
		// Each call frees the context it was given.
		if c, err = windows.CertEnumCertificatesInStore(h, c); err != nil {
			break
		}
		der := bytes.Clone(unsafe.Slice(c.EncodedCert, c.Length))
		out = append(out, pfxCert{DER: der, HasKey: hasKey(c) || canAcquireKey(c)})
	}
	return out, nil
}

// canAcquireKey opens the private key linked to c, which works for the in-memory keys of a pfx read
// without persisting them. The handle is cached on c and freed with it.
func canAcquireKey(c *windows.CertContext) bool {
	var key windows.Handle
	var spec uint32
	var free bool
	flags := uint32(windows.CRYPT_ACQUIRE_CACHE_FLAG | windows.CRYPT_ACQUIRE_SILENT_FLAG | windows.CRYPT_ACQUIRE_ALLOW_NCRYPT_KEY_FLAG)
	return windows.CryptAcquireCertificatePrivateKey(c, flags, nil, &key, &spec, &free) == nil
}

func (winSystem) Open(location, name string, write bool) (store, error) {
	flags := uint32(windows.CERT_SYSTEM_STORE_CURRENT_USER)
	if location == "LocalMachine" || location == "Service" {
		flags = map[bool]uint32{true: windows.CERT_SYSTEM_STORE_LOCAL_MACHINE, false: windows.CERT_SYSTEM_STORE_SERVICES}[location == "LocalMachine"]
		if write && !windows.GetCurrentProcessToken().IsElevated() {
			return nil, fmt.Errorf("changing the store %s\\%s needs an agent running as administrator", location, name)
		}
	}
	if !write {
		flags |= windows.CERT_STORE_READONLY_FLAG | windows.CERT_STORE_OPEN_EXISTING_FLAG
	}
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0, flags, uintptr(unsafe.Pointer(n)))
	switch {
	case err == nil:
		return &winStore{h: h, where: location + `\` + name}, nil
	case !write && errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		// A store such as WebHosting exists only once something made it; read, it holds nothing.
		return emptyStore{}, nil
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil, fmt.Errorf("open the store %s\\%s: %w (a change here needs an agent running as administrator)", location, name, err)
	}
	return nil, fmt.Errorf("open the store %s\\%s: %w", location, name, err)
}

type emptyStore struct{}

func (emptyStore) Find([]byte) (bool, bool, error) { return false, false, nil }
func (emptyStore) AddCert([]byte) error            { return errors.New("the store is open read-only") }
func (emptyStore) ImportPFX([]byte, string, []byte, bool, bool) error {
	return errors.New("the store is open read-only")
}
func (emptyStore) Delete([]byte) error { return errors.New("the store is open read-only") }
func (emptyStore) Close()              {}

type winStore struct {
	h     windows.Handle
	where string
}

// find returns the context of the certificate thumb in h, nil when it is not there; the caller frees it.
func find(h windows.Handle, thumb []byte) (*windows.CertContext, error) {
	hash := windows.CryptHashBlob{Size: uint32(len(thumb)), Data: &thumb[0]}
	c, err := windows.CertFindCertificateInStore(h, encoding, 0, windows.CERT_FIND_SHA1_HASH, unsafe.Pointer(&hash), nil)
	if err != nil {
		if errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) {
			return nil, nil
		}
		return nil, err
	}
	return c, nil
}

func (s *winStore) Find(thumb []byte) (bool, bool, error) {
	c, err := find(s.h, thumb)
	if err != nil {
		return false, false, fmt.Errorf("search the store %s: %w", s.where, err)
	}
	if c == nil {
		return false, false, nil
	}
	defer windows.CertFreeCertificateContext(c)
	return true, hasKey(c), nil
}

// add puts c into the store unless a copy is there already.
func (s *winStore) add(c *windows.CertContext) error {
	err := windows.CertAddCertificateContextToStore(s.h, c, windows.CERT_STORE_ADD_NEW, nil)
	if err != nil && !errors.Is(err, windows.Errno(windows.CRYPT_E_EXISTS)) {
		return fmt.Errorf("add to the store %s: %w", s.where, err)
	}
	return nil
}

func (s *winStore) AddCert(der []byte) error {
	c, err := windows.CertCreateCertificateContext(encoding, &der[0], uint32(len(der)))
	if err != nil {
		return fmt.Errorf("read the certificate: %w", err)
	}
	defer windows.CertFreeCertificateContext(c)
	return s.add(c)
}

func (s *winStore) ImportPFX(data []byte, password string, thumb []byte, exportable, machineKey bool) error {
	flags := uint32(windows.CRYPT_USER_KEYSET)
	if machineKey {
		flags = windows.CRYPT_MACHINE_KEYSET
	}
	if exportable {
		flags |= windows.CRYPT_EXPORTABLE
	}
	// This import keeps the pfx's private keys on the machine; the memory store only carries
	// the certificate, with its link to the key, into the system store.
	h, err := importPFX(data, password, flags)
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(h, 0)
	c, err := find(h, thumb)
	if err != nil {
		return err
	}
	if c == nil {
		return errors.New("the certificate read before is not in the pfx file any more")
	}
	defer windows.CertFreeCertificateContext(c)
	return s.add(c)
}

func (s *winStore) Delete(thumb []byte) error {
	for {
		c, err := find(s.h, thumb)
		if err != nil {
			return fmt.Errorf("search the store %s: %w", s.where, err)
		}
		if c == nil {
			return nil
		}
		// This frees c, also on failure.
		if err := windows.CertDeleteCertificateFromStore(c); err != nil {
			return fmt.Errorf("remove from the store %s: %w", s.where, err)
		}
	}
}

func (s *winStore) Close() { windows.CertCloseStore(s.h, 0) }
