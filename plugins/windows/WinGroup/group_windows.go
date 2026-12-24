// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	netapi                  = windows.NewLazySystemDLL("netapi32.dll")
	netLocalGroupGetInfo    = netapi.NewProc("NetLocalGroupGetInfo")
	netLocalGroupAdd        = netapi.NewProc("NetLocalGroupAdd")
	netLocalGroupSetInfo    = netapi.NewProc("NetLocalGroupSetInfo")
	netLocalGroupDel        = netapi.NewProc("NetLocalGroupDel")
	netLocalGroupGetMembers = netapi.NewProc("NetLocalGroupGetMembers")
	netLocalGroupAddMembers = netapi.NewProc("NetLocalGroupAddMembers")
	netLocalGroupDelMembers = netapi.NewProc("NetLocalGroupDelMembers")
)

const (
	nerrGroupNotFound  = 2220
	maxPreferredLength = 0xffffffff
)

type localGroupInfo1 struct{ name, comment *uint16 }

type membersInfo2 struct {
	sid           *windows.SID
	sidUsage      uint32
	domainAndName *uint16
}

type netGroups struct{}

func open() (groups, error) { return netGroups{}, nil }

// netErr turns a NET_API_STATUS into an error naming what failed; access denied says what rights are needed.
func netErr(rc uintptr, format string, a ...any) error {
	if rc == 0 {
		return nil
	}
	err := syscall.Errno(rc)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf(format+": %w (this needs an agent running as administrator)", append(a, err)...)
	}
	return fmt.Errorf(format+": %w", append(a, err)...)
}

func ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func (netGroups) Get(name string) (string, bool, error) {
	var buf *byte
	rc, _, _ := netLocalGroupGetInfo.Call(0, uintptr(unsafe.Pointer(ptr(name))), 1, uintptr(unsafe.Pointer(&buf)))
	if rc == nerrGroupNotFound || rc == uintptr(windows.ERROR_NO_SUCH_ALIAS) {
		return "", false, nil
	}
	if err := netErr(rc, "read the group %s", name); err != nil {
		return "", false, err
	}
	defer windows.NetApiBufferFree(buf)
	return windows.UTF16PtrToString((*localGroupInfo1)(unsafe.Pointer(buf)).comment), true, nil
}

func (netGroups) Create(name, description string) error {
	info := localGroupInfo1{ptr(name), ptr(description)}
	rc, _, _ := netLocalGroupAdd.Call(0, 1, uintptr(unsafe.Pointer(&info)), 0)
	return netErr(rc, "create the group %s", name)
}

func (netGroups) SetDescription(name, description string) error {
	comment := ptr(description) // LOCALGROUP_INFO_1002 holds the comment alone
	rc, _, _ := netLocalGroupSetInfo.Call(0, uintptr(unsafe.Pointer(ptr(name))), 1002, uintptr(unsafe.Pointer(&comment)), 0)
	return netErr(rc, "set the description of %s", name)
}

func (netGroups) Delete(name string) error {
	rc, _, _ := netLocalGroupDel.Call(0, uintptr(unsafe.Pointer(ptr(name))))
	return netErr(rc, "delete the group %s", name)
}

func (netGroups) Members(name string) ([]member, error) {
	var buf *byte
	var read, total uint32
	var resume uintptr // PDWORD_PTR: 8 bytes on x64
	rc, _, _ := netLocalGroupGetMembers.Call(0, uintptr(unsafe.Pointer(ptr(name))), 2, uintptr(unsafe.Pointer(&buf)),
		maxPreferredLength, uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&resume)))
	if err := netErr(rc, "list the members of %s", name); err != nil {
		return nil, err
	}
	if buf == nil {
		return nil, nil
	}
	defer windows.NetApiBufferFree(buf)
	var out []member
	for _, m := range unsafe.Slice((*membersInfo2)(unsafe.Pointer(buf)), read) {
		out = append(out, member{m.sid.String(), windows.UTF16PtrToString(m.domainAndName)})
	}
	return out, nil
}

// Resolve reads .\name as this machine's account, as the lookup does not know the dot.
func (netGroups) Resolve(account string) (member, error) {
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
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return member{sid.String(), account}, nil
	}
	if domain != "" {
		name = domain + `\` + name
	}
	return member{sid.String(), name}, nil
}

func (netGroups) AddMember(group, sid string) error {
	return changeMember(netLocalGroupAddMembers, group, sid, "add")
}

func (netGroups) RemoveMember(group, sid string) error {
	return changeMember(netLocalGroupDelMembers, group, sid, "remove")
}

// changeMember calls NetLocalGroupAddMembers or NetLocalGroupDelMembers with one LOCALGROUP_MEMBERS_INFO_0.
func changeMember(proc *windows.LazyProc, group, sid, verb string) error {
	s, err := windows.StringToSid(sid)
	if err != nil {
		return err
	}
	rc, _, _ := proc.Call(0, uintptr(unsafe.Pointer(ptr(group))), 0, uintptr(unsafe.Pointer(&s)), 1)
	return netErr(rc, "%s the member %s in %s", verb, sid, group)
}
