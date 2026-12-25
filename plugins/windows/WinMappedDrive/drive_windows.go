// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	mpr                   = windows.NewLazySystemDLL("mpr.dll")
	wNetGetConnection     = mpr.NewProc("WNetGetConnectionW")
	wNetAddConnection2    = mpr.NewProc("WNetAddConnection2W")
	wNetCancelConnection2 = mpr.NewProc("WNetCancelConnection2W")
)

const (
	resourcetypeDisk     = 1
	connectUpdateProfile = 1

	errorBadDevice         = 1200
	errorConnectionUnavail = 1201 // remembered, not connected now
	errorNotConnected      = 2250
)

// netResource is NETRESOURCEW.
type netResource struct {
	scope, typ, displayType, usage uint32
	localName, remoteName          *uint16
	comment, provider              *uint16
}

type wnetDrives struct{}

func open() (drives, error) { return wnetDrives{}, nil }

func ptr(s string) *uint16 {
	if s == "" {
		return nil
	}
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func wnetErr(rc uintptr, format string, a ...any) error {
	if rc == 0 {
		return nil
	}
	err := syscall.Errno(rc)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf(format+": %w (the share refused the account, or this needs other rights)", append(a, err)...)
	}
	return fmt.Errorf(format+": %w", append(a, err)...)
}

func (wnetDrives) Get(letter string) (mapping, bool, error) {
	n := uint32(260)
	for {
		buf := make([]uint16, n)
		rc, _, _ := wNetGetConnection.Call(uintptr(unsafe.Pointer(ptr(letter))), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		switch rc {
		case 0, errorConnectionUnavail:
			return mapping{Path: windows.UTF16ToString(buf), User: savedUser(letter), Connected: rc == 0}, true, nil
		case errorNotConnected, errorBadDevice:
			return mapping{}, false, nil
		case uintptr(windows.ERROR_MORE_DATA):
			continue // n now holds the size needed
		}
		return mapping{}, false, wnetErr(rc, "read the mapping of %s", letter)
	}
}

// savedUser is the user name a remembered mapping connects with, kept in the profile under Network\<letter>.
func savedUser(letter string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Network\`+letter[:1], registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("UserName")
	return v
}

// Local reports a letter that a disk, a removable drive, a CD drive or a RAM disk holds.
func (wnetDrives) Local(letter string) (bool, error) {
	t := windows.GetDriveType(ptr(letter + `\`))
	return t != windows.DRIVE_NO_ROOT_DIR && t != windows.DRIVE_UNKNOWN && t != windows.DRIVE_REMOTE, nil
}

func (wnetDrives) Add(letter, path, user, password string) error {
	nr := netResource{typ: resourcetypeDisk, localName: ptr(letter), remoteName: ptr(path)}
	// An empty password or user name goes as NULL: the agent's own account or saved credentials.
	rc, _, _ := wNetAddConnection2.Call(uintptr(unsafe.Pointer(&nr)), uintptr(unsafe.Pointer(ptr(password))), uintptr(unsafe.Pointer(ptr(user))), connectUpdateProfile)
	return wnetErr(rc, "map %s to %s", letter, path)
}

// Remove does not force: a mapping with files open on it fails rather than losing their unsaved data.
func (wnetDrives) Remove(letter string) error {
	rc, _, _ := wNetCancelConnection2.Call(uintptr(unsafe.Pointer(ptr(letter))), connectUpdateProfile, 0)
	return wnetErr(rc, "remove the mapping of %s", letter)
}
