// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// SetComputerNameExW has no wrapper in x/sys/windows.
var setComputerNameEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetComputerNameExW")

// tcpipParameters holds Hostname, the name in use, and NV Hostname, the name after the next restart.
const tcpipParameters = `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`

type winHost struct{}

func open() (host, error) { return winHost{}, nil }

func (winHost) Active() (string, error) {
	buf := make([]uint16, 256)
	for {
		n := uint32(len(buf))
		err := windows.GetComputerNameEx(windows.ComputerNamePhysicalDnsHostname, &buf[0], &n)
		if err == nil {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if !errors.Is(err, windows.ERROR_MORE_DATA) || int(n) <= len(buf) {
			return "", fmt.Errorf("read the computer name: %w", err)
		}
		buf = make([]uint16, n)
	}
}

func (winHost) Pending() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, tcpipParameters, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf(`read HKLM\%s: %w`, tcpipParameters, err)
	}
	defer k.Close()
	v, _, err := k.GetStringValue("NV Hostname")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf(`read HKLM\%s\NV Hostname: %w`, tcpipParameters, err)
	}
	return v, nil
}

func (winHost) DomainJoined() (bool, string, error) {
	var name *uint16
	var typ uint32
	if err := windows.NetGetJoinInformation(nil, &name, &typ); err != nil {
		return false, "", fmt.Errorf("read whether the machine is joined to a domain: %w", err)
	}
	if name == nil {
		return typ == windows.NetSetupDomainName, "(unknown)", nil
	}
	defer windows.NetApiBufferFree((*byte)(unsafe.Pointer(name)))
	return typ == windows.NetSetupDomainName, windows.UTF16PtrToString(name), nil
}

func (winHost) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("renaming the computer needs an agent running as administrator")
	}
	if err := setComputerNameEx.Find(); err != nil {
		return fmt.Errorf("SetComputerNameExW: %w", err)
	}
	return nil
}

func (winHost) SetName(name string) error {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	ok, _, callErr := setComputerNameEx.Call(uintptr(windows.ComputerNamePhysicalDnsHostname), uintptr(unsafe.Pointer(p)))
	if ok != 0 {
		return nil
	}
	if errors.Is(callErr, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("SetComputerNameExW: %w (renaming the computer needs an agent running as administrator)", callErr)
	}
	return fmt.Errorf("SetComputerNameExW: %w", callErr)
}
