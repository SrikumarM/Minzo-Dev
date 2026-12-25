// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/windows/internal/token"
)

const needsAdmin = "reading or changing audit entries needs an agent running as administrator, which holds the right to manage auditing (SeSecurityPrivilege)"

type winObjects struct{}

// open turns SeSecurityPrivilege on in the task's own token, which reading and writing a SACL both need.
func open() (objects, error) {
	if err := token.EnablePrivilege("SeSecurityPrivilege", needsAdmin); err != nil {
		return nil, err
	}
	return winObjects{}, nil
}

// fail names what failed: a refusal says what rights the task needs, a missing key says so.
func fail(what, path string, err error) error {
	switch {
	case errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) || errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return fmt.Errorf("%s %s: %w (%s)", what, path, err, needsAdmin)
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND):
		return fmt.Errorf("the input path %q does not exist", path)
	}
	return fmt.Errorf("%s %s: %w", what, path, err)
}

func objectType(registry bool) windows.SE_OBJECT_TYPE {
	if registry {
		return windows.SE_REGISTRY_KEY
	}
	return windows.SE_FILE_OBJECT
}

// Resolve takes a SID string as it is, and reads .\name as this machine's account, as the lookup does not
// know the dot. Copied from WinAcl.
func (winObjects) Resolve(account string) (string, string, error) {
	if strings.HasPrefix(strings.ToUpper(account), "S-1-") {
		sid, err := windows.StringToSid(account)
		if err != nil {
			return "", "", fmt.Errorf("%s is not a valid SID", account)
		}
		return sid.String(), nameOf(sid, sid.String()), nil
	}
	if rest, ok := strings.CutPrefix(account, `.\`); ok {
		host, err := windows.ComputerName()
		if err != nil {
			return "", "", err
		}
		account = host + `\` + rest
	}
	sid, _, _, err := windows.LookupSID("", account)
	if errors.Is(err, windows.ERROR_NONE_MAPPED) {
		return "", "", fmt.Errorf("the account %s is not found", account)
	}
	if err != nil {
		return "", "", fmt.Errorf("look up the account %s: %w", account, err)
	}
	return sid.String(), nameOf(sid, account), nil
}

// nameOf is DOMAIN\name for the log, or def when the SID maps to no account. Copied from WinAcl.
func nameOf(sid *windows.SID, def string) string {
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return def
	}
	if domain != "" {
		return domain + `\` + name
	}
	return name
}

func (winObjects) Get(path string, registry bool) (sacl, error) {
	sd, err := windows.GetNamedSecurityInfo(path, objectType(registry), windows.SACL_SECURITY_INFORMATION)
	if err != nil {
		return sacl{}, fail("read the audit entries of", path, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return sacl{}, fail("read the audit entries of", path, err)
	}
	s := sacl{Protected: control&windows.SE_SACL_PROTECTED != 0}
	list, _, err := sd.SACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && list == nil {
		return s, nil // most paths have no audit list at all
	}
	if err != nil {
		return sacl{}, fail("read the audit entries of", path, err)
	}
	for i := range uint32(list.AceCount) {
		// SYSTEM_AUDIT_ACE has the layout of ACCESS_ALLOWED_ACE: header, mask, SID.
		var a *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &a); err != nil {
			return sacl{}, fail("read the audit entries of", path, err)
		}
		e := ace{Type: a.Header.AceType, Flags: a.Header.AceFlags, Mask: uint32(a.Mask)}
		if e.Type == typeAudit {
			e.SID = (*windows.SID)(unsafe.Pointer(&a.SidStart)).String()
		} else {
			e.Raw = append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(a)), a.Header.AceSize)...)
		}
		s.Entries = append(s.Entries, e)
	}
	return s, nil
}

// buildACL writes an access list by hand, in the given order. Copied from WinAcl.
func buildACL(entries []ace) ([]byte, error) {
	b := make([]byte, 8, 1024)
	for _, e := range entries {
		if e.Raw != nil {
			b = append(b, e.Raw...)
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
		return nil, errors.New("the audit list would be larger than 64 KB")
	}
	b[0] = 2 // ACL_REVISION
	if slices.ContainsFunc(entries, func(e ace) bool { return e.Raw != nil }) {
		b[0] = 4 // ACL_REVISION_DS, which object entries need
	}
	binary.LittleEndian.PutUint16(b[2:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[4:], uint16(len(entries)))
	return b, nil
}

// Set keeps the list's protection as it was, so a write never turns inheritance on or off.
func (winObjects) Set(path string, registry bool, explicit []ace, protected bool) error {
	b, err := buildACL(explicit)
	if err != nil {
		return fail("build the audit list of", path, err)
	}
	info := windows.SECURITY_INFORMATION(windows.SACL_SECURITY_INFORMATION | windows.UNPROTECTED_SACL_SECURITY_INFORMATION)
	if protected {
		info = windows.SACL_SECURITY_INFORMATION | windows.PROTECTED_SACL_SECURITY_INFORMATION
	}
	if err := windows.SetNamedSecurityInfo(path, objectType(registry), info, nil, nil, nil, (*windows.ACL)(unsafe.Pointer(&b[0]))); err != nil {
		return fail("write the audit entries of", path, err)
	}
	return nil
}
