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
	ufLockout              = 0x10
	ufPasswdCantChange     = 0x40
	ufDontExpirePasswd     = 0x10000
	userPrivUser           = 1
	logon32LogonNetwork    = 3
	logon32ProviderDefault = 0
)

// userInfo3 is USER_INFO_3, field for field; Go lays it out as C does on 64-bit Windows.
type userInfo3 struct {
	name, password              *uint16
	passwordAge, priv           uint32
	homeDir, comment            *uint16
	flags                       uint32
	scriptPath                  *uint16
	authFlags                   uint32
	fullName, usrComment, parms *uint16
	workstations                *uint16
	lastLogon, lastLogoff       uint32
	acctExpires, maxStorage     uint32
	unitsPerWeek                uint32
	logonHours                  *byte
	badPwCount, numLogons       uint32
	logonServer                 *uint16
	countryCode, codePage       uint32
	userID, primaryGroupID      uint32
	profile, homeDirDrive       *uint16
	passwordExpired             uint32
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
	// The lockout bit can only be cleared, which unlocks the account; setting it does nothing.
	if !a.Locked {
		flags &^= ufLockout
	}
	return flags
}

func (netUsers) info(name string) (*userInfo3, *byte, uintptr) {
	var buf *byte
	if rc := windows.NetUserGetInfo(nil, ptr(name), 3, &buf); rc != nil {
		var e syscall.Errno
		errors.As(rc, &e)
		return nil, nil, uintptr(e)
	}
	return (*userInfo3)(unsafe.Pointer(buf)), buf, 0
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
		HomeDir: windows.UTF16PtrToString(i.homeDir), Script: windows.UTF16PtrToString(i.scriptPath), Profile: windows.UTF16PtrToString(i.profile),
		Locked: i.flags&ufLockout != 0, PasswordExpired: i.passwordExpired != 0,
	}, true, nil
}

func setInfo(name string, level uintptr, data unsafe.Pointer, what string) error {
	rc, _, _ := netUserSetInfo.Call(0, uintptr(unsafe.Pointer(ptr(name))), level, uintptr(data), 0)
	return netErr(rc, "set the %s of %s", what, name)
}

func (n netUsers) Create(name, password string, a account) error {
	u := userInfo1{name: ptr(name), password: ptr(password), priv: userPrivUser, comment: ptr(a.Description), flags: toFlags(ufScript, a),
		homeDir: ptr(a.HomeDir), scriptPath: ptr(a.Script)}
	rc, _, _ := netUserAdd.Call(0, 1, uintptr(unsafe.Pointer(&u)), 0)
	if err := netErr(rc, "create the user %s", name); err != nil {
		return err
	}
	if a.FullName == "" && a.Profile == "" {
		return nil
	}
	return n.Update(name, a) // the full name and the profile path have no place in USER_INFO_1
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
	for _, t := range []struct {
		level     uintptr
		want, has string
		what      string
	}{{1006, a.HomeDir, windows.UTF16PtrToString(i.homeDir), "home directory"}, {1009, a.Script, windows.UTF16PtrToString(i.scriptPath), "logon script"},
		{1052, a.Profile, windows.UTF16PtrToString(i.profile), "profile path"}} {
		if t.want != t.has {
			v := ptr(t.want)
			if err := setInfo(name, t.level, unsafe.Pointer(&v), t.what); err != nil {
				return err
			}
		}
	}
	if flags := toFlags(i.flags, a); flags != i.flags {
		if err := setInfo(name, 1008, unsafe.Pointer(&flags), "account flags"); err != nil {
			return err
		}
	}
	return nil
}

// SetPasswordExpired writes USER_INFO_3 back as read, with only password_expired changed; the password field
// reads as NULL, which leaves the password as it is.
func (n netUsers) SetPasswordExpired(name string, expired bool) error {
	i, buf, rc := n.info(name)
	if err := netErr(rc, "read the user %s", name); err != nil {
		return err
	}
	defer windows.NetApiBufferFree(buf)
	i.password, i.passwordExpired = nil, 0
	if expired {
		i.passwordExpired = 1
	}
	return setInfo(name, 3, unsafe.Pointer(i), "password expiry")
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
