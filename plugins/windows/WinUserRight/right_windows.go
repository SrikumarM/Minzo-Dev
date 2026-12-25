// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi                            = windows.NewLazySystemDLL("advapi32.dll")
	lsaOpenPolicy                     = advapi.NewProc("LsaOpenPolicy")
	lsaClose                          = advapi.NewProc("LsaClose")
	lsaFreeMemory                     = advapi.NewProc("LsaFreeMemory")
	lsaEnumerateAccountsWithUserRight = advapi.NewProc("LsaEnumerateAccountsWithUserRight")
	lsaAddAccountRights               = advapi.NewProc("LsaAddAccountRights")
	lsaRemoveAccountRights            = advapi.NewProc("LsaRemoveAccountRights")
)

// Access rights from ntsecapi.h, and the two NTSTATUS values read here.
const (
	policyViewLocalInformation = 0x00000001
	policyCreateAccount        = 0x00000010
	policyLookupNames          = 0x00000800

	statusNoMoreEntries   = 0x8000001A
	statusNoSuchPrivilege = 0xC0000060
)

type lsaPolicy struct{}

func open() (policy, error) { return lsaPolicy{}, nil }

// lsaErr turns an NTSTATUS into an error; access denied says what rights are needed.
func lsaErr(rc uintptr, format string, a ...any) error {
	if rc == 0 {
		return nil
	}
	err := windows.NTStatus(uint32(rc)).Errno()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf(format+": %w (this needs an agent running as administrator)", append(a, err)...)
	}
	return fmt.Errorf(format+": %w", append(a, err)...)
}

// withPolicy opens the local policy with access, runs fn and closes it.
func withPolicy(access uint32, fn func(h uintptr) error) error {
	var attrs windows.OBJECT_ATTRIBUTES // LSA_OBJECT_ATTRIBUTES has the same layout; only Length is used
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h uintptr
	rc, _, _ := lsaOpenPolicy.Call(0, uintptr(unsafe.Pointer(&attrs)), uintptr(access), uintptr(unsafe.Pointer(&h)))
	if err := lsaErr(rc, "open the local security policy"); err != nil {
		return err
	}
	defer lsaClose.Call(h)
	return fn(h)
}

func rightString(right string) (*windows.NTUnicodeString, error) {
	return windows.NewNTUnicodeString(right) // LSA_UNICODE_STRING has the same layout
}

func (lsaPolicy) Holders(right string) ([]member, error) {
	us, err := rightString(right)
	if err != nil {
		return nil, err
	}
	var out []member
	err = withPolicy(policyViewLocalInformation|policyLookupNames, func(h uintptr) error {
		var buf unsafe.Pointer
		var count uint32
		rc, _, _ := lsaEnumerateAccountsWithUserRight.Call(h, uintptr(unsafe.Pointer(us)), uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&count)))
		switch uint32(rc) {
		case statusNoMoreEntries:
			return nil // nobody holds it
		case statusNoSuchPrivilege:
			return fmt.Errorf("the input name is %q, which is not a right or privilege this machine knows", right)
		}
		if err := lsaErr(rc, "list the accounts with %s", right); err != nil {
			return err
		}
		defer lsaFreeMemory.Call(uintptr(buf))
		// The buffer is an array of LSA_ENUMERATION_INFORMATION, each one PSID.
		for _, sid := range unsafe.Slice((**windows.SID)(buf), count) {
			out = append(out, named(sid))
		}
		return nil
	})
	return out, err
}

// named gives a security id its DOMAIN\name, or the id itself for an account that no longer exists.
func named(sid *windows.SID) member {
	s := sid.String()
	name, domain, _, err := sid.LookupAccount("")
	if err != nil || name == "" {
		return member{s, s}
	}
	if domain != "" {
		name = domain + `\` + name
	}
	return member{s, name}
}

// Resolve takes a name, .\name for this machine, or a security id (also as *S-1-...).
func (lsaPolicy) Resolve(account string) (member, error) {
	if s := strings.TrimPrefix(account, "*"); strings.HasPrefix(strings.ToUpper(s), "S-1-") {
		sid, err := windows.StringToSid(s)
		if err != nil {
			return member{}, fmt.Errorf("%s is not a valid security id", account)
		}
		return named(sid), nil
	}
	if rest, ok := strings.CutPrefix(account, `.\`); ok {
		host, err := windows.ComputerName()
		if err != nil {
			return member{}, err
		}
		account = host + `\` + rest
	}
	sid, _, _, err := windows.LookupSID("", account)
	if errors.Is(err, windows.ERROR_NONE_MAPPED) {
		return member{}, fmt.Errorf("the account %s is not found", account)
	}
	if err != nil {
		return member{}, fmt.Errorf("look up the account %s: %w", account, err)
	}
	return named(sid), nil
}

// Self is the user and every group of the agent's process token.
func (lsaPolicy) Self() (string, []string, error) {
	t := windows.GetCurrentProcessToken()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", nil, fmt.Errorf("read the account the agent runs as: %w", err)
	}
	g, err := t.GetTokenGroups()
	if err != nil {
		return "", nil, fmt.Errorf("read the groups of the agent's account: %w", err)
	}
	var groups []string
	for _, a := range g.AllGroups() {
		groups = append(groups, a.Sid.String())
	}
	return u.User.Sid.String(), groups, nil
}

func (lsaPolicy) Add(right, sid string) error {
	return changeRight(right, sid, policyLookupNames|policyCreateAccount, func(h uintptr, s *windows.SID, us *windows.NTUnicodeString) uintptr {
		rc, _, _ := lsaAddAccountRights.Call(h, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(us)), 1)
		return rc
	}, "give")
}

func (lsaPolicy) Remove(right, sid string) error {
	return changeRight(right, sid, policyLookupNames, func(h uintptr, s *windows.SID, us *windows.NTUnicodeString) uintptr {
		rc, _, _ := lsaRemoveAccountRights.Call(h, uintptr(unsafe.Pointer(s)), 0, uintptr(unsafe.Pointer(us)), 1)
		return rc
	}, "take")
}

func changeRight(right, sid string, access uint32, call func(h uintptr, s *windows.SID, us *windows.NTUnicodeString) uintptr, verb string) error {
	s, err := windows.StringToSid(sid)
	if err != nil {
		return err
	}
	us, err := rightString(right)
	if err != nil {
		return err
	}
	return withPolicy(access, func(h uintptr) error {
		return lsaErr(call(h, s, us), "%s %s for %s", verb, right, sid)
	})
}
