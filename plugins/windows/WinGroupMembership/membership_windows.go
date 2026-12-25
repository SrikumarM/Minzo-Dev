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

	"minzo.dev/plugins/windows/internal/token"
)

// The member calls follow plugins/windows/WinGroup, copied as a task cannot import another task.
var (
	netapi                  = windows.NewLazySystemDLL("netapi32.dll")
	netLocalGroupGetInfo    = netapi.NewProc("NetLocalGroupGetInfo")
	netLocalGroupGetMembers = netapi.NewProc("NetLocalGroupGetMembers")
	netLocalGroupAddMembers = netapi.NewProc("NetLocalGroupAddMembers")
	netLocalGroupDelMembers = netapi.NewProc("NetLocalGroupDelMembers")
)

const (
	nerrGroupNotFound  = 2220
	maxPreferredLength = 0xffffffff
)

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

// Get checks the group with NetLocalGroupGetInfo, then reads its security id.
func (netGroups) Get(name string) (string, bool, error) {
	var buf *byte
	rc, _, _ := netLocalGroupGetInfo.Call(0, uintptr(unsafe.Pointer(ptr(name))), 0, uintptr(unsafe.Pointer(&buf)))
	if rc == nerrGroupNotFound || rc == uintptr(windows.ERROR_NO_SUCH_ALIAS) {
		return "", false, nil
	}
	if err := netErr(rc, "read the group %s", name); err != nil {
		return "", false, err
	}
	windows.NetApiBufferFree(buf)
	sid, _, _, err := windows.LookupSID("", name)
	if err != nil {
		return "", false, fmt.Errorf("look up the group %s: %w", name, err)
	}
	return sid.String(), true, nil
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
		n := windows.UTF16PtrToString(m.domainAndName)
		if n == "" {
			n = m.sid.String() // a deleted account shows by its security id
		}
		out = append(out, member{m.sid.String(), n})
	}
	return out, nil
}

// Resolve takes a name, .\name for this machine, or a security id (also as *S-1-...), which may belong
// to a deleted account.
func (netGroups) Resolve(account string) (member, error) {
	if s := strings.TrimPrefix(account, "*"); strings.HasPrefix(strings.ToUpper(s), "S-1-") {
		sid, err := windows.StringToSid(s)
		if err != nil {
			return member{}, fmt.Errorf("%s is not a valid security id", account)
		}
		name, domain, _, err := sid.LookupAccount("")
		if err != nil || name == "" {
			return member{sid.String(), sid.String()}, nil
		}
		if domain != "" {
			name = domain + `\` + name
		}
		return member{sid.String(), name}, nil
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
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return member{sid.String(), account}, nil
	}
	if domain != "" {
		name = domain + `\` + name
	}
	return member{sid.String(), name}, nil
}

// Self is the user and every group of the agent's process token.
func (netGroups) Self() (string, []string, error) {
	user, err := token.User()
	if err != nil {
		return "", nil, err
	}
	g, err := windows.GetCurrentProcessToken().GetTokenGroups()
	if err != nil {
		return "", nil, fmt.Errorf("read the groups of the agent's account: %w", err)
	}
	var groups []string
	for _, a := range g.AllGroups() {
		groups = append(groups, a.Sid.String())
	}
	return user, groups, nil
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
