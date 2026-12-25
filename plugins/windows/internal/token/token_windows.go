// SPDX-License-Identifier: Apache-2.0

//go:build windows

package token

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procAdjust = windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")

// User is the security id of the user of the agent's process token.
func User() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read the account the agent runs as: %w", err)
	}
	return u.User.Sid.String(), nil
}

// EnablePrivilege turns a privilege of the process token on, or fails with notHeld when the token does not
// hold it. It calls AdjustTokenPrivileges itself, as the x/sys wrapper drops ERROR_NOT_ALL_ASSIGNED, the only
// sign that the token does not hold the privilege.
func EnablePrivilege(name, notHeld string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return fmt.Errorf("open the task's own token: %w", err)
	}
	defer token.Close()
	p := windows.Tokenprivileges{PrivilegeCount: 1, Privileges: [1]windows.LUIDAndAttributes{{Attributes: windows.SE_PRIVILEGE_ENABLED}}}
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &p.Privileges[0].Luid); err != nil {
		return fmt.Errorf("look up the privilege %s: %w", name, err)
	}
	r, _, e := procAdjust.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&p)), 0, 0, 0)
	if r == 0 {
		return fmt.Errorf("turn on the privilege %s: %w", name, e)
	}
	if errors.Is(e, windows.ERROR_NOT_ALL_ASSIGNED) {
		return errors.New(notHeld)
	}
	return nil
}
