// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Credential Manager calls have no wrappers in x/sys/windows.
var (
	advapi32                = windows.NewLazySystemDLL("advapi32.dll")
	credRead                = advapi32.NewProc("CredReadW")
	credWrite               = advapi32.NewProc("CredWriteW")
	credDelete              = advapi32.NewProc("CredDeleteW")
	credFree                = advapi32.NewProc("CredFree")
	credMarshalCredential   = advapi32.NewProc("CredMarshalCredentialW")
	credUnmarshalCredential = advapi32.NewProc("CredUnmarshalCredentialW")
)

const (
	credPreserveBlob = 0x1 // CRED_PRESERVE_CREDENTIAL_BLOB
	certCredential   = 1   // CertCredential, a CRED_MARSHAL_TYPE
)

type winStore struct{}

func open() (store, error) {
	if err := credRead.Find(); err != nil {
		return nil, fmt.Errorf("the Credential Manager is not available: %w", err)
	}
	return winStore{}, nil
}

// plain turns the errors a user can act on into plain text.
func plain(op string, err error) error {
	if errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION) {
		return fmt.Errorf("%s: the account the agent runs as has no loaded user profile, so it has no credential store; run the agent as an account whose profile Windows loads, such as LocalSystem or a service account with a profile", op)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func optPtr(s string) (*uint16, error) {
	if s == "" {
		return nil, nil
	}
	return windows.UTF16PtrFromString(s)
}

func (winStore) Read(target string, typ uint32) (*cred, error) {
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return nil, err
	}
	var p *credentialW
	if ok, _, callErr := credRead.Call(uintptr(unsafe.Pointer(t)), uintptr(typ), 0, uintptr(unsafe.Pointer(&p))); ok == 0 {
		if errors.Is(callErr, windows.ERROR_NOT_FOUND) {
			return nil, nil
		}
		return nil, plain("read the credential "+target, callErr)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(p)))
	c := &cred{
		Type:    p.Type,
		Target:  windows.UTF16PtrToString(p.TargetName),
		User:    windows.UTF16PtrToString(p.UserName),
		Persist: p.Persist,
		Alias:   windows.UTF16PtrToString(p.TargetAlias),
		Comment: windows.UTF16PtrToString(p.Comment),
	}
	// Windows never hands out the secret of a domain entry; its size reads as 0.
	if !isDomain(typ) {
		c.BlobKnown = true
		if p.CredentialBlobSize > 0 && p.CredentialBlob != nil {
			c.Blob = append([]byte(nil), unsafe.Slice(p.CredentialBlob, p.CredentialBlobSize)...)
		}
	}
	if p.AttributeCount > 0 && p.Attributes != nil {
		for _, a := range unsafe.Slice(p.Attributes, p.AttributeCount) {
			v := []byte{}
			if a.ValueSize > 0 && a.Value != nil {
				v = append(v, unsafe.Slice(a.Value, a.ValueSize)...)
			}
			c.Attrs = append(c.Attrs, attr{windows.UTF16PtrToString(a.Keyword), v})
		}
	}
	if isCert(typ) {
		if thumb, err := unmarshalCert(c.User); err == nil {
			c.User = thumb
		}
	}
	return c, nil
}

func (winStore) Write(c cred, keepBlob bool) error {
	var w credentialW
	var err error
	w.Type, w.Persist = c.Type, c.Persist
	if w.TargetName, err = windows.UTF16PtrFromString(c.Target); err != nil {
		return err
	}
	user := c.User
	if isCert(c.Type) && user != "" {
		if user, err = marshalCert(user); err != nil {
			return err
		}
	}
	if w.UserName, err = optPtr(user); err != nil {
		return err
	}
	if w.Comment, err = optPtr(c.Comment); err != nil {
		return err
	}
	if w.TargetAlias, err = optPtr(c.Alias); err != nil {
		return err
	}
	flags := uintptr(0)
	if keepBlob {
		flags = credPreserveBlob
	} else if len(c.Blob) > 0 {
		w.CredentialBlobSize, w.CredentialBlob = uint32(len(c.Blob)), &c.Blob[0]
	}
	attrs := make([]credAttrW, len(c.Attrs))
	for i, a := range c.Attrs {
		if attrs[i].Keyword, err = windows.UTF16PtrFromString(a.Keyword); err != nil {
			return err
		}
		if len(a.Value) > 0 {
			attrs[i].ValueSize, attrs[i].Value = uint32(len(a.Value)), &a.Value[0]
		}
	}
	if len(attrs) > 0 {
		w.AttributeCount, w.Attributes = uint32(len(attrs)), &attrs[0]
	}
	if ok, _, callErr := credWrite.Call(uintptr(unsafe.Pointer(&w)), flags); ok == 0 {
		return plain("write the credential "+c.Target, callErr)
	}
	return nil
}

func (winStore) Delete(target string, typ uint32) error {
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	if ok, _, callErr := credDelete.Call(uintptr(unsafe.Pointer(t)), uintptr(typ), 0); ok == 0 && !errors.Is(callErr, windows.ERROR_NOT_FOUND) {
		return plain("delete the credential "+target, callErr)
	}
	return nil
}

// marshalCert turns a SHA-1 thumbprint into the user name Windows expects for a certificate credential.
func marshalCert(thumb string) (string, error) {
	b, err := hex.DecodeString(thumb)
	if err != nil || len(b) != 20 {
		return "", fmt.Errorf("the thumbprint %q is not 40 hex digits", thumb)
	}
	info := certCredentialInfo{Size: uint32(unsafe.Sizeof(certCredentialInfo{}))}
	copy(info.Hash[:], b)
	var out *uint16
	if ok, _, callErr := credMarshalCredential.Call(certCredential, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&out))); ok == 0 {
		return "", fmt.Errorf("marshal the certificate thumbprint: %w", callErr)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(out)))
	return windows.UTF16PtrToString(out), nil
}

// unmarshalCert reads the thumbprint back out of a marshalled certificate user name.
func unmarshalCert(user string) (string, error) {
	p, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return "", err
	}
	var kind uint32
	var info *certCredentialInfo
	if ok, _, callErr := credUnmarshalCredential.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&info))); ok == 0 {
		return "", callErr
	}
	defer credFree.Call(uintptr(unsafe.Pointer(info)))
	if kind != certCredential {
		return "", errors.New("not a certificate credential")
	}
	return strings.ToUpper(hex.EncodeToString(info.Hash[:])), nil
}
