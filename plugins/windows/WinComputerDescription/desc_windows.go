// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"minzo.dev/plugins/internal/task"
)

// The value behind each input, under HKLM.
var places = map[string]struct{ key, value string }{
	"description":  {`SYSTEM\CurrentControlSet\Services\LanmanServer\Parameters`, "srvcomment"},
	"organization": {`SOFTWARE\Microsoft\Windows NT\CurrentVersion`, "RegisteredOrganization"},
	"owner":        {`SOFTWARE\Microsoft\Windows NT\CurrentVersion`, "RegisteredOwner"},
}

// NetServerSetInfo has no wrapper in x/sys/windows; level 1005 sets only the server comment.
var netServerSetInfo = windows.NewLazySystemDLL("netapi32.dll").NewProc("NetServerSetInfo")

type winMachine struct{}

func open() (machine, error) { return winMachine{}, nil }

func (winMachine) Get(input string) (string, error) {
	p := places[input]
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, p.key, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", fmt.Errorf(`read HKLM\%s: %w`, p.key, err)
	}
	defer k.Close()
	v, _, err := k.GetStringValue(p.value)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf(`read HKLM\%s\%s: %w`, p.key, p.value, err)
	}
	return v, nil
}

func (winMachine) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("this change needs an agent running as administrator")
	}
	return nil
}

func (winMachine) Set(input, value string) error {
	p := places[input]
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, p.key, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return fmt.Errorf(`open HKLM\%s: %w`, p.key, err)
	}
	defer k.Close()
	if err := k.SetStringValue(p.value, value); err != nil {
		return fmt.Errorf(`write HKLM\%s\%s: %w`, p.key, p.value, err)
	}
	if input == "description" {
		// The registry keeps it; the Server service shows it at once only when told.
		if err := liveComment(value); err != nil {
			task.Log("The Server service did not take the new description now (%v); it shows it from its next start", err)
		}
	}
	return nil
}

func liveComment(value string) error {
	if err := netServerSetInfo.Find(); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	info := struct{ comment *uint16 }{p}
	if rc, _, _ := netServerSetInfo.Call(0, 1005, uintptr(unsafe.Pointer(&info)), 0); rc != 0 {
		return windows.Errno(rc)
	}
	return nil
}
