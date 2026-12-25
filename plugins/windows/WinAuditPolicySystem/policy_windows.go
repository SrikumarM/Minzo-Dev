// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/windows/internal/token"
)

// The audit policy calls of advapi32, which x/sys does not wrap. Each returns a BOOLEAN (a byte) and
// sets the last error on failure.
var (
	advapi32          = windows.NewLazySystemDLL("advapi32.dll")
	procQuery         = advapi32.NewProc("AuditQuerySystemPolicy")
	procSet           = advapi32.NewProc("AuditSetSystemPolicy")
	procEnumerateSubs = advapi32.NewProc("AuditEnumerateSubCategories")
	procLookupSubName = advapi32.NewProc("AuditLookupSubCategoryNameW")
	procFree          = advapi32.NewProc("AuditFree")
)

// policyNone is POLICY_AUDIT_EVENT_NONE, which AuditSetSystemPolicy reads as "stop auditing".
const policyNone = 0x4

// auditPolicyInformation is AUDIT_POLICY_INFORMATION: GUID, ULONG, GUID, 36 bytes with no padding.
type auditPolicyInformation struct {
	SubCategory windows.GUID
	Auditing    uint32
	Category    windows.GUID
}

const needsAdmin = "reading or setting the audit policy needs an agent running as administrator, which holds the right to manage auditing (SeSecurityPrivilege)"

func ok(r uintptr) bool { return byte(r) != 0 }

// fail names what failed; a refusal says what rights the task needs.
func fail(what string, err error) error {
	if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return errors.New(needsAdmin)
	}
	return fmt.Errorf("%s: %w", what, err)
}

type winPolicy struct{}

// open turns SeSecurityPrivilege on in the task's own token, which both the read and the write need.
func open() (policy, error) {
	if err := token.EnablePrivilege("SeSecurityPrivilege", needsAdmin); err != nil {
		return nil, err
	}
	return winPolicy{}, nil
}

func parse(s string) (windows.GUID, error) {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		return g, fmt.Errorf("%s is not a GUID", s)
	}
	return g, nil
}

func (winPolicy) Subcategories(category string) ([]string, error) {
	cat, err := parse(category)
	if err != nil {
		return nil, err
	}
	var arr *windows.GUID
	var n uint32
	r, _, e := procEnumerateSubs.Call(uintptr(unsafe.Pointer(&cat)), 0, uintptr(unsafe.Pointer(&arr)), uintptr(unsafe.Pointer(&n)))
	if !ok(r) {
		return nil, fail("list the subcategories of "+category, e)
	}
	if arr == nil {
		return nil, nil
	}
	defer procFree.Call(uintptr(unsafe.Pointer(arr)))
	var out []string
	for _, s := range unsafe.Slice(arr, n) {
		out = append(out, s.String())
	}
	return out, nil
}

func (winPolicy) Get(sub string) (uint32, error) {
	g, err := parse(sub)
	if err != nil {
		return 0, err
	}
	var info *auditPolicyInformation
	r, _, e := procQuery.Call(uintptr(unsafe.Pointer(&g)), 1, uintptr(unsafe.Pointer(&info)))
	if !ok(r) {
		return 0, fail("read the audit policy of "+sub, e)
	}
	defer procFree.Call(uintptr(unsafe.Pointer(info)))
	return info.Auditing, nil
}

// Set writes the bits, then reads them back. The documentation does not say whether success alone clears a
// failure bit already set, so when the read shows the old bit kept, it stops the auditing and writes again.
func (w winPolicy) Set(sub string, bits uint32) error {
	g, err := parse(sub)
	if err != nil {
		return err
	}
	write := func(v uint32) error {
		info := auditPolicyInformation{SubCategory: g, Auditing: v}
		if r, _, e := procSet.Call(uintptr(unsafe.Pointer(&info)), 1); !ok(r) {
			return fail("write the audit policy of "+sub, e)
		}
		return nil
	}
	check := func() (bool, error) {
		cur, err := w.Get(sub)
		return cur&(auditSuccess|auditFailure) == bits, err
	}
	if bits == 0 {
		if err := write(policyNone); err != nil {
			return err
		}
	} else {
		if err := write(bits); err != nil {
			return err
		}
		if done, err := check(); done || err != nil {
			return err
		}
		if err := write(policyNone); err != nil {
			return err
		}
		if err := write(bits); err != nil {
			return err
		}
	}
	if done, err := check(); err != nil || !done {
		if err == nil {
			err = errors.New("Windows kept another value; a group policy may set it")
		}
		return fmt.Errorf("the audit policy of %s did not take the new value: %w", sub, err)
	}
	return nil
}

func (winPolicy) Name(sub string) string {
	g, err := parse(sub)
	if err != nil {
		return ""
	}
	var name *uint16
	if r, _, _ := procLookupSubName.Call(uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&name))); !ok(r) {
		return ""
	}
	defer procFree.Call(uintptr(unsafe.Pointer(name)))
	return windows.UTF16PtrToString(name)
}
