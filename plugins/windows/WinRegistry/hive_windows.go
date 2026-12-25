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
	regLoadKey   = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegLoadKeyW")
	regUnLoadKey = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegUnLoadKeyW")
)

// loadHiveFile loads file at HKLM\mount. It needs an elevated agent, which holds the backup and restore
// privileges; they are turned on for this process only. An existing key named mount makes the load fail,
// so a hive another program loaded there is never unloaded by this task.
func loadHiveFile(file, mount string) (func() error, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("loading the input hive needs an agent running as administrator")
	}
	if err := enablePrivileges("SeBackupPrivilege", "SeRestorePrivilege"); err != nil {
		return nil, fmt.Errorf("turn on the privileges to load the input hive: %w", err)
	}
	m, err := windows.UTF16PtrFromString(mount)
	if err != nil {
		return nil, err
	}
	f, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return nil, err
	}
	if rc, _, _ := regLoadKey.Call(uintptr(windows.HKEY_LOCAL_MACHINE), uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(f))); rc != 0 {
		return nil, fmt.Errorf("load the input hive %s at HKLM\\%s: %w (a hive in use, such as the profile of a signed-in user, cannot be loaded)", file, mount, syscall.Errno(rc))
	}
	return func() error {
		if rc, _, _ := regUnLoadKey.Call(uintptr(windows.HKEY_LOCAL_MACHINE), uintptr(unsafe.Pointer(m))); rc != 0 {
			return syscall.Errno(rc)
		}
		return nil
	}, nil
}

func enablePrivileges(names ...string) error {
	var t windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &t); err != nil {
		return err
	}
	defer t.Close()
	for _, n := range names {
		p, err := windows.UTF16PtrFromString(n)
		if err != nil {
			return err
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		if err := windows.LookupPrivilegeValue(nil, p, &tp.Privileges[0].Luid); err != nil {
			return fmt.Errorf("%s: %w", n, err)
		}
		tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
		if err := windows.AdjustTokenPrivileges(t, false, &tp, 0, nil, nil); err != nil {
			return fmt.Errorf("%s: %w", n, err)
		}
	}
	return nil
}
