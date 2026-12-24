// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	netapi                  = windows.NewLazySystemDLL("netapi32.dll")
	netUserAdd              = netapi.NewProc("NetUserAdd")
	netUserSetInfo          = netapi.NewProc("NetUserSetInfo")
	netUserDel              = netapi.NewProc("NetUserDel")
	netUserGetLocalGroups   = netapi.NewProc("NetUserGetLocalGroups")
	netLocalGroupAddMembers = netapi.NewProc("NetLocalGroupAddMembers")
	netLocalGroupDelMembers = netapi.NewProc("NetLocalGroupDelMembers")
	logonUser               = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")
)

const (
	nerrUserNotFound       = 2221
	nerrGroupNotFound      = 2220
	nerrPasswordTooShort   = 2245
	maxPreferredLength     = 0xffffffff
	ufScript               = 0x1
	ufAccountDisable       = 0x2
	ufPasswdCantChange     = 0x40
	ufDontExpirePasswd     = 0x10000
	userPrivUser           = 1
	logon32LogonNetwork    = 3
	logon32ProviderDefault = 0
)

type userInfo20 struct {
	name, fullName, comment *uint16
	flags, userID           uint32
}

type userInfo1 struct {
	name, password    *uint16
	passwordAge, priv uint32
	homeDir, comment  *uint16
	flags             uint32
	scriptPath        *uint16
}

type netUsers struct{}

func open() (users, error) { return netUsers{}, nil }

// netErr turns a NET_API_STATUS into an error naming what failed, and says what rights a change needs.
func netErr(rc uintptr, format string, a ...any) error {
	switch rc {
	case 0:
		return nil
	case uintptr(windows.ERROR_ACCESS_DENIED):
		return fmt.Errorf(format+": access denied (this needs an agent running as administrator)", a...)
	case nerrPasswordTooShort:
		return fmt.Errorf(format+": the password does not meet the machine's password policy (length, complexity or history)", a...)
	case nerrGroupNotFound, uintptr(windows.ERROR_NO_SUCH_ALIAS):
		return fmt.Errorf(format+": the local group does not exist", a...)
	}
	return fmt.Errorf(format+": %w", append(a, syscall.Errno(rc))...)
}

func ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func toFlags(flags uint32, a account) uint32 {
	for bit, on := range map[uint32]bool{ufDontExpirePasswd: a.NeverExpires, ufPasswdCantChange: a.CannotChange, ufAccountDisable: a.Disabled} {
		if on {
			flags |= bit
		} else {
			flags &^= bit
		}
	}
	return flags
}

func (netUsers) info(name string) (*userInfo20, *byte, uintptr) {
	var buf *byte
	if rc := windows.NetUserGetInfo(nil, ptr(name), 20, &buf); rc != nil {
		var e syscall.Errno
		errors.As(rc, &e)
		return nil, nil, uintptr(e)
	}
	return (*userInfo20)(unsafe.Pointer(buf)), buf, 0
}

func (n netUsers) Get(name string) (account, bool, error) {
	i, buf, rc := n.info(name)
	if rc == nerrUserNotFound {
		return account{}, false, nil
	}
	if err := netErr(rc, "read the user %s", name); err != nil {
		return account{}, false, err
	}
	defer windows.NetApiBufferFree(buf)
	return account{
		FullName: windows.UTF16PtrToString(i.fullName), Description: windows.UTF16PtrToString(i.comment),
		NeverExpires: i.flags&ufDontExpirePasswd != 0, CannotChange: i.flags&ufPasswdCantChange != 0, Disabled: i.flags&ufAccountDisable != 0,
	}, true, nil
}

func setInfo(name string, level uintptr, data unsafe.Pointer, what string) error {
	rc, _, _ := netUserSetInfo.Call(0, uintptr(unsafe.Pointer(ptr(name))), level, uintptr(data), 0)
	return netErr(rc, "set the %s of %s", what, name)
}

func (n netUsers) Create(name, password string, a account) error {
	u := userInfo1{name: ptr(name), password: ptr(password), priv: userPrivUser, comment: ptr(a.Description), flags: toFlags(ufScript, a)}
	rc, _, _ := netUserAdd.Call(0, 1, uintptr(unsafe.Pointer(&u)), 0)
	if err := netErr(rc, "create the user %s", name); err != nil {
		return err
	}
	if a.FullName == "" {
		return nil
	}
	full := ptr(a.FullName)
	return setInfo(name, 1011, unsafe.Pointer(&full), "full name")
}

// Update sets each part that differs; the flags word is read again so bits this task does not own are kept.
func (n netUsers) Update(name string, a account) error {
	i, buf, rc := n.info(name)
	if err := netErr(rc, "read the user %s", name); err != nil {
		return err
	}
	defer windows.NetApiBufferFree(buf)
	if a.FullName != windows.UTF16PtrToString(i.fullName) {
		full := ptr(a.FullName)
		if err := setInfo(name, 1011, unsafe.Pointer(&full), "full name"); err != nil {
			return err
		}
	}
	if a.Description != windows.UTF16PtrToString(i.comment) {
		comment := ptr(a.Description)
		if err := setInfo(name, 1007, unsafe.Pointer(&comment), "description"); err != nil {
			return err
		}
	}
	if flags := toFlags(i.flags, a); flags != i.flags {
		if err := setInfo(name, 1008, unsafe.Pointer(&flags), "account flags"); err != nil {
			return err
		}
	}
	return nil
}

func (netUsers) SetPassword(name, password string) error {
	p := ptr(password)
	return setInfo(name, 1003, unsafe.Pointer(&p), "password")
}

// PasswordMatches tries a network logon. Errors that Windows gives only after the password was
// accepted, such as a disabled account or a missing logon right, count as a match.
func (netUsers) PasswordMatches(name, password string) (bool, error) {
	var token windows.Token
	ok, _, err := logonUser.Call(uintptr(unsafe.Pointer(ptr(name))), uintptr(unsafe.Pointer(ptr("."))), uintptr(unsafe.Pointer(ptr(password))),
		logon32LogonNetwork, logon32ProviderDefault, uintptr(unsafe.Pointer(&token)))
	if ok != 0 {
		token.Close()
		return true, nil
	}
	switch {
	case errors.Is(err, windows.ERROR_LOGON_FAILURE):
		return false, nil
	case errors.Is(err, windows.ERROR_ACCOUNT_DISABLED), errors.Is(err, windows.ERROR_ACCOUNT_RESTRICTION),
		errors.Is(err, windows.ERROR_PASSWORD_EXPIRED), errors.Is(err, windows.ERROR_PASSWORD_MUST_CHANGE),
		errors.Is(err, windows.ERROR_LOGON_TYPE_NOT_GRANTED), errors.Is(err, windows.ERROR_ACCOUNT_EXPIRED),
		errors.Is(err, windows.ERROR_INVALID_LOGON_HOURS), errors.Is(err, windows.ERROR_INVALID_WORKSTATION):
		return true, nil
	}
	return false, fmt.Errorf("test the password of %s: %w", name, err)
}

func (netUsers) Delete(name string) error {
	rc, _, _ := netUserDel.Call(0, uintptr(unsafe.Pointer(ptr(name))))
	return netErr(rc, "delete the user %s", name)
}

func (netUsers) Groups(name string) ([]string, error) {
	var buf *byte
	var read, total uint32
	rc, _, _ := netUserGetLocalGroups.Call(0, uintptr(unsafe.Pointer(ptr(name))), 0, 0, uintptr(unsafe.Pointer(&buf)),
		maxPreferredLength, uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)))
	if err := netErr(rc, "list the local groups of %s", name); err != nil {
		return nil, err
	}
	if buf == nil {
		return nil, nil
	}
	defer windows.NetApiBufferFree(buf)
	var out []string
	for _, p := range unsafe.Slice((**uint16)(unsafe.Pointer(buf)), read) {
		out = append(out, windows.UTF16PtrToString(p))
	}
	return out, nil
}

func (netUsers) AddToGroup(group, name string) error {
	return changeMember(netLocalGroupAddMembers, group, name, "add %s to the group %s")
}

func (netUsers) RemoveFromGroup(group, name string) error {
	return changeMember(netLocalGroupDelMembers, group, name, "remove %s from the group %s")
}

// changeMember passes one LOCALGROUP_MEMBERS_INFO_3 naming the local account as COMPUTER\name,
// so a domain account of the same name is never picked.
func changeMember(proc *windows.LazyProc, group, name, what string) error {
	host, err := windows.ComputerName()
	if err != nil {
		return err
	}
	member := ptr(host + `\` + name)
	rc, _, _ := proc.Call(0, uintptr(unsafe.Pointer(ptr(group))), 3, uintptr(unsafe.Pointer(&member)), 1)
	return netErr(rc, what, name, group)
}
