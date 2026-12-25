// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	typeAllow = 0
	typeDeny  = 1
)

type winObjects struct{}

func open() objects { return winObjects{} }

// fail names what failed; a refusal says what rights the change needs.
func fail(what string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		return fmt.Errorf("%s: %w (this needs an agent running as administrator, or one that may change the path's access)", what, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (winObjects) Get(path string) (security, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return security{}, fail("read the access list of "+path, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return security{}, fail("read the access list of "+path, err)
	}
	s := security{Protected: control&windows.SE_DACL_PROTECTED != 0}
	dacl, _, err := sd.DACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && dacl == nil {
		s.NullDACL = true
		return s, nil
	}
	if err != nil {
		return security{}, fail("read the access list of "+path, err)
	}
	for i := range uint32(dacl.AceCount) {
		var a *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &a); err != nil {
			return security{}, fail("read the access list of "+path, err)
		}
		e := ace{Type: a.Header.AceType, Flags: a.Header.AceFlags, Mask: uint32(a.Mask)}
		if e.Type == typeAllow || e.Type == typeDeny {
			e.SID = (*windows.SID)(unsafe.Pointer(&a.SidStart)).String()
		} else {
			e.Raw = append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(a)), a.Header.AceSize)...)
		}
		s.Entries = append(s.Entries, e)
	}
	return s, nil
}

// buildACL writes an access list by hand, in the given order: SetEntriesInAcl would reorder the entries.
// A raw entry's flags are written back from Flags, so a copied inherited entry loses its inherited mark.
func buildACL(entries []ace) ([]byte, error) {
	b := make([]byte, 8, 1024)
	for _, e := range entries {
		if e.Raw != nil {
			at := len(b)
			b = append(b, e.Raw...)
			b[at+1] = e.Flags
			continue
		}
		sid, err := windows.StringToSid(e.SID)
		if err != nil {
			return nil, err
		}
		sidBytes := unsafe.Slice((*byte)(unsafe.Pointer(sid)), sid.Len())
		b = append(b, e.Type, e.Flags)
		b = binary.LittleEndian.AppendUint16(b, uint16(8+len(sidBytes)))
		b = binary.LittleEndian.AppendUint32(b, e.Mask)
		b = append(b, sidBytes...)
	}
	if len(b) > 0xffff {
		return nil, errors.New("the access list would be larger than 64 KB")
	}
	b[0] = 2 // ACL_REVISION
	if slices.ContainsFunc(entries, func(e ace) bool { return e.Raw != nil }) {
		b[0] = 4 // ACL_REVISION_DS, which object entries need
	}
	binary.LittleEndian.PutUint16(b[2:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[4:], uint16(len(entries)))
	return b, nil
}

// SetDACL passes the protection explicitly, so the parent's entries are added back or kept out as asked.
// On a folder Windows also updates the inherited entries of everything below.
func (winObjects) SetDACL(path string, explicit []ace, protected bool) error {
	b, err := buildACL(explicit)
	if err != nil {
		return fail("build the access list of "+path, err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if protected {
		info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, (*windows.ACL)(unsafe.Pointer(&b[0])), nil); err != nil {
		return fail("write the access list of "+path, err)
	}
	return nil
}
