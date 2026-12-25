// SPDX-License-Identifier: Apache-2.0

package service

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errCannotRestart = errors.New("restarting the machine needs the agent installed as a Windows service running as an account with the right to shut down the system, such as LocalSystem")

// CanRestart says why this agent cannot restart its machine, nil when it can: it must run as a
// Windows service whose account holds the shut-down right, which it turns on here.
func CanRestart() error {
	if !IsService() {
		return errCannotRestart
	}
	return enableShutdown()
}

var procAdjustTokenPrivileges = windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")

// enableShutdown turns on SeShutdownPrivilege in the process token; even LocalSystem holds it
// turned off.
func enableShutdown() error {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return fmt.Errorf("the agent's token could not be opened: %w", err)
	}
	defer tok.Close()
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeShutdownPrivilege"), &luid); err != nil {
		return fmt.Errorf("the shut-down right could not be looked up: %w", err)
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1,
		Privileges: [1]windows.LUIDAndAttributes{{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}}}
	// Called directly, as windows.AdjustTokenPrivileges drops the ERROR_NOT_ALL_ASSIGNED that
	// says the account does not hold the right.
	r, _, e := procAdjustTokenPrivileges.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0)
	switch {
	case r == 0:
		return fmt.Errorf("the shut-down right could not be turned on: %w", e)
	case errors.Is(e, windows.ERROR_NOT_ALL_ASSIGNED):
		return errCannotRestart
	}
	return nil
}

// RestartMachine restarts the machine at once, closing programs, with a planned maintenance
// reason and msg in the system log. It returns once the restart is under way.
func RestartMachine(msg string) error {
	if err := enableShutdown(); err != nil {
		return err
	}
	if r := []rune(strings.ReplaceAll(msg, "\x00", "")); len(r) > 500 {
		msg = string(r[:500])
	} else {
		msg = string(r)
	}
	m, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return err
	}
	return windows.InitiateSystemShutdownEx(nil, m, 0, true, true,
		windows.SHTDN_REASON_MAJOR_APPLICATION|windows.SHTDN_REASON_MINOR_MAINTENANCE|windows.SHTDN_REASON_FLAG_PLANNED)
}
