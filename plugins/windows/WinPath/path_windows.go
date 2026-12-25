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

// regEnv keeps the variables as the values of one registry key, as Windows does.
type regEnv struct {
	k    registry.Key
	name string
}

func open(scope string, readOnly bool) (envStore, error) {
	if scope == "user" {
		return openKey(registry.CURRENT_USER, `Environment`, `HKCU\Environment`, readOnly)
	}
	return openKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, `HKLM\...\Session Manager\Environment`, readOnly)
}

// openKey opens root\path; the tests point it at a key of their own.
func openKey(root registry.Key, path, name string, readOnly bool) (envStore, error) {
	access := uint32(registry.QUERY_VALUE)
	if !readOnly {
		access |= registry.SET_VALUE
	}
	k, err := registry.OpenKey(root, path, access)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, fmt.Errorf("open %s: %w (changing machine variables needs an agent running as administrator)", name, err)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	return &regEnv{k: k, name: name}, nil
}

// Get reads the raw value: GetStringValue leaves %NAME% references unexpanded.
func (e *regEnv) Get(name string) (string, bool, bool, error) {
	v, typ, err := e.k.GetStringValue(name)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		return "", false, false, nil
	case errors.Is(err, registry.ErrUnexpectedType):
		return "", false, false, fmt.Errorf("the variable %s in %s is not a string (registry type %d)", name, e.name, typ)
	case err != nil:
		return "", false, false, fmt.Errorf("read %s from %s: %w", name, e.name, err)
	}
	return v, typ == registry.EXPAND_SZ, true, nil
}

func (e *regEnv) Set(name, value string, expand bool) error {
	if expand {
		return e.k.SetExpandStringValue(name, value)
	}
	return e.k.SetStringValue(name, value)
}

var sendMessageTimeout = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

// broadcast tells every top-level window that the environment changed, waiting at most 5 seconds.
func broadcast() error {
	const hwndBroadcast, wmSettingChange, smtoAbortIfHung = 0xffff, 0x1a, 0x2
	p, _ := windows.UTF16PtrFromString("Environment")
	var result uintptr
	if r, _, err := sendMessageTimeout.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(p)),
		smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result))); r == 0 {
		return err
	}
	return nil
}
