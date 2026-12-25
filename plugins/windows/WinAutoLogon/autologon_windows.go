// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const winlogonKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon`

// secretName is the LSA secret Winlogon reads the auto logon password from.
const secretName = "DefaultPassword"

// The LSA calls have no wrappers in x/sys/windows.
var (
	advapi32               = windows.NewLazySystemDLL("advapi32.dll")
	lsaOpenPolicy          = advapi32.NewProc("LsaOpenPolicy")
	lsaClose               = advapi32.NewProc("LsaClose")
	lsaFreeMemory          = advapi32.NewProc("LsaFreeMemory")
	lsaStorePrivateData    = advapi32.NewProc("LsaStorePrivateData")
	lsaRetrievePrivateData = advapi32.NewProc("LsaRetrievePrivateData")
)

// Policy rights: read a secret, and create or change one.
const (
	policyGetPrivateInformation = 0x4
	policyCreateSecret          = 0x20
)

type winLogon struct{}

func open() (winlogon, error) { return winLogon{}, nil }

func (winLogon) Values() (map[string]string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, winlogonKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil, fmt.Errorf(`read HKLM\%s: %w`, winlogonKey, err)
	}
	defer k.Close()
	out := map[string]string{}
	for _, name := range []string{vAuto, vUser, vDomain, vPlainPwd, vCount} {
		// Other tools write AutoAdminLogon or AutoLogonCount as text or as a number: take either.
		v, _, err := k.GetStringValue(name)
		if errors.Is(err, registry.ErrUnexpectedType) {
			var n uint64
			if n, _, err = k.GetIntegerValue(name); err == nil {
				v = strconv.FormatUint(n, 10)
			}
		}
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf(`read the Winlogon value %s: %w`, name, err)
		}
		out[name] = v
	}
	return out, nil
}

func writeKey() (registry.Key, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return 0, errors.New("changing automatic logon needs an agent running as administrator")
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, winlogonKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0, fmt.Errorf(`open HKLM\%s: %w`, winlogonKey, err)
	}
	return k, nil
}

func (winLogon) SetString(name, value string) error {
	k, err := writeKey()
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

func (winLogon) SetCount(n uint32) error {
	k, err := writeKey()
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetDWordValue(vCount, n)
}

func (winLogon) Delete(name string) error {
	k, err := writeKey()
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// policy opens the local LSA policy with access; close it with lsaClose.
func policy(access uint32) (windows.Handle, error) {
	if err := lsaOpenPolicy.Find(); err != nil {
		return 0, err
	}
	var attrs windows.OBJECT_ATTRIBUTES
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h windows.Handle
	st, _, _ := lsaOpenPolicy.Call(0, uintptr(unsafe.Pointer(&attrs)), uintptr(access), uintptr(unsafe.Pointer(&h)))
	if st != 0 {
		if windows.NTStatus(st) == windows.STATUS_ACCESS_DENIED {
			return 0, errNoRights
		}
		return 0, fmt.Errorf("open the LSA policy: %w", windows.NTStatus(st).Errno())
	}
	return h, nil
}

func (winLogon) Secret() (string, bool, error) {
	h, err := policy(policyGetPrivateInformation)
	if err != nil {
		return "", false, err
	}
	defer lsaClose.Call(uintptr(h))
	key, err := windows.NewNTUnicodeString(secretName)
	if err != nil {
		return "", false, err
	}
	var data *windows.NTUnicodeString
	st, _, _ := lsaRetrievePrivateData.Call(uintptr(h), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&data)))
	switch windows.NTStatus(st) {
	case 0:
	case windows.STATUS_OBJECT_NAME_NOT_FOUND:
		return "", false, nil
	case windows.STATUS_ACCESS_DENIED:
		return "", false, errNoRights
	default:
		return "", false, fmt.Errorf("read the stored auto logon password: %w", windows.NTStatus(st).Errno())
	}
	if data == nil {
		return "", true, nil
	}
	defer lsaFreeMemory.Call(uintptr(unsafe.Pointer(data)))
	if data.Buffer == nil || data.Length == 0 {
		return "", true, nil
	}
	return windows.UTF16ToString(unsafe.Slice(data.Buffer, data.Length/2)), true, nil
}

// store writes the secret, or deletes it when data is nil.
func store(data *windows.NTUnicodeString) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing automatic logon needs an agent running as administrator")
	}
	h, err := policy(policyCreateSecret)
	if errors.Is(err, errNoRights) {
		return errors.New("changing the stored auto logon password needs an agent running as administrator")
	}
	if err != nil {
		return err
	}
	defer lsaClose.Call(uintptr(h))
	key, err := windows.NewNTUnicodeString(secretName)
	if err != nil {
		return err
	}
	st, _, _ := lsaStorePrivateData.Call(uintptr(h), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(data)))
	if st != 0 && !(data == nil && windows.NTStatus(st) == windows.STATUS_OBJECT_NAME_NOT_FOUND) {
		return windows.NTStatus(st).Errno()
	}
	return nil
}

func (winLogon) SetSecret(password string) error {
	data, err := windows.NewNTUnicodeString(password)
	if err != nil {
		return errors.New("the password cannot be stored")
	}
	return store(data)
}

func (winLogon) DeleteSecret() error { return store(nil) }

func (winLogon) ComputerName() (string, error) {
	n, err := windows.ComputerName()
	if err != nil {
		return "", fmt.Errorf("read the computer name: %w", err)
	}
	return n, nil
}
