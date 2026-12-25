// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"minzo.dev/plugins/internal/winps"
)

// None of these has a wrapper in x/sys/windows.
var (
	kernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	getUserDefaultLocaleName   = kernel32.NewProc("GetUserDefaultLocaleName")
	getSystemDefaultLocaleName = kernel32.NewProc("GetSystemDefaultLocaleName")
	lcidToLocaleName           = kernel32.NewProc("LCIDToLocaleName")
	isValidLocaleName          = kernel32.NewProc("IsValidLocaleName")
	getUserGeoID               = kernel32.NewProc("GetUserGeoID")
	setUserGeoID               = kernel32.NewProc("SetUserGeoID")
	getGeoInfo                 = kernel32.NewProc("GetGeoInfoW")
	advapi32                   = windows.NewLazySystemDLL("advapi32.dll")
	regLoadKey                 = advapi32.NewProc("RegLoadKeyW")
	regUnLoadKey               = advapi32.NewProc("RegUnLoadKeyW")
	regSetValueEx              = advapi32.NewProc("RegSetValueExW")
)

const (
	localeNameMax  = 85 // LOCALE_NAME_MAX_LENGTH
	geoClassNation = 16
	geoISO2        = 4
	// nlsLocale holds, as its default value, the system locale's LCID in hex from the next start.
	nlsLocale   = `SYSTEM\CurrentControlSet\Control\Nls\Locale`
	profileList = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`
)

// copied are the agent account's keys that hold its regional settings and keyboard layouts.
var copied = []string{`Control Panel\International`, `Keyboard Layout`}

// The International module's own cmdlets are the only way to set the whole format or the system locale.
const (
	setCultureScript      = `Set-Culture -CultureInfo ([string]$params.name)`
	setSystemLocaleScript = `Set-WinSystemLocale -SystemLocale ([string]$params.name)`
)

type winMachine struct{}

func open() (machine, error) { return winMachine{}, nil }

// localeName calls a ...LocaleName function; lcid is passed first when withLCID, as LCIDToLocaleName needs.
func localeName(proc *windows.LazyProc, withLCID bool, lcid uint32) (string, error) {
	buf := make([]uint16, localeNameMax)
	var n uintptr
	var err error
	if withLCID {
		n, _, err = proc.Call(uintptr(lcid), uintptr(unsafe.Pointer(&buf[0])), localeNameMax, 0)
	} else {
		n, _, err = proc.Call(uintptr(unsafe.Pointer(&buf[0])), localeNameMax)
	}
	if n == 0 {
		return "", fmt.Errorf("%s: %w", proc.Name, err)
	}
	return windows.UTF16ToString(buf), nil
}

func (winMachine) ValidLocale(name string) bool {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil || isValidLocaleName.Find() != nil {
		return false
	}
	ok, _, _ := isValidLocaleName.Call(uintptr(unsafe.Pointer(p)))
	return ok != 0
}

func (winMachine) ValidGeo(id int) bool {
	if getGeoInfo.Find() != nil || id > 1<<31-1 {
		return false
	}
	buf := make([]uint16, 8)
	n, _, _ := getGeoInfo.Call(uintptr(id), geoISO2, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	return n != 0
}

func (winMachine) Geo() (int, error) {
	if err := getUserGeoID.Find(); err != nil {
		return 0, err
	}
	id, _, _ := getUserGeoID.Call(geoClassNation)
	return int(int32(id)), nil
}

func (winMachine) SetGeo(id int) error {
	if err := setUserGeoID.Find(); err != nil {
		return err
	}
	if ok, _, err := setUserGeoID.Call(uintptr(id)); ok == 0 {
		return fmt.Errorf("SetUserGeoID: %w", err)
	}
	return nil
}

func (winMachine) Format() (string, error) { return localeName(getUserDefaultLocaleName, false, 0) }

func (winMachine) SetFormat(name string) error {
	return winps.Run(winps.Script{Code: setCultureScript, Module: "International"}, map[string]string{"name": name}, nil)
}

func (winMachine) SystemLocale() (string, string, error) {
	now, err := localeName(getSystemDefaultLocaleName, false, 0)
	if err != nil {
		return "", "", err
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, nlsLocale, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return now, now, nil
	}
	defer k.Close()
	hex, _, err := k.GetStringValue("")
	lcid, perr := strconv.ParseUint(strings.TrimSpace(hex), 16, 32)
	if err != nil || perr != nil {
		return now, now, nil
	}
	next, err := localeName(lcidToLocaleName, true, uint32(lcid))
	if err != nil {
		return now, now, nil
	}
	return next, now, nil
}

func (winMachine) SetSystemLocale(name string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing the system locale needs an agent running as administrator")
	}
	return winps.Run(winps.Script{Code: setSystemLocaleScript, Module: "International"}, map[string]string{"name": name}, nil)
}

// readTree reads every value under root\path and its subkeys, keyed by subkey path, NUL, value name.
func readTree(root registry.Key, path string) (map[string]regValue, error) {
	out := map[string]regValue{}
	var walk func(rel string) error
	walk = func(rel string) error {
		full := path
		if rel != "" {
			full += `\` + rel
		}
		k, err := registry.OpenKey(root, full, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", full, err)
		}
		defer k.Close()
		names, err := k.ReadValueNames(-1)
		if err != nil {
			return fmt.Errorf("read %s: %w", full, err)
		}
		for _, name := range names {
			n, typ, err := k.GetValue(name, nil)
			if err != nil {
				return fmt.Errorf("read %s\\%s: %w", full, name, err)
			}
			buf := make([]byte, n)
			if n > 0 {
				if n, typ, err = k.GetValue(name, buf); err != nil {
					return fmt.Errorf("read %s\\%s: %w", full, name, err)
				}
			}
			out[rel+"\x00"+name] = regValue{typ, buf[:n]}
		}
		subs, err := k.ReadSubKeyNames(-1)
		if err != nil {
			return fmt.Errorf("read %s: %w", full, err)
		}
		for _, s := range subs {
			if rel != "" {
				s = rel + `\` + s
			}
			if err := walk(s); err != nil {
				return err
			}
		}
		return nil
	}
	return out, walk("")
}

// enablePrivileges turns on the backup and restore privileges that loading a hive needs.
func enablePrivileges() error {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return errNoRights
	}
	defer tok.Close()
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
		var luid windows.LUID
		if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid); err != nil {
			return errNoRights
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1, Privileges: [1]windows.LUIDAndAttributes{{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}}}
		if err := windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil); err != nil {
			return errNoRights
		}
	}
	return nil
}

// eachProfile calls fn with a label and the HKEY_USERS path of each profile to copy to, the default
// profile loaded for the call and unloaded after it.
func eachProfile(fn func(label, prefix string) error) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileList, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return fmt.Errorf(`read HKLM\%s: %w`, profileList, err)
	}
	dir, _, err := k.GetStringValue("Default")
	k.Close()
	if err != nil {
		return fmt.Errorf("find the default user profile: %w", err)
	}
	if dir, err = registry.ExpandString(dir); err != nil {
		return err
	}
	if err := fn(`the welcome screen (HKU\.DEFAULT)`, ".DEFAULT"); err != nil {
		return err
	}
	if err := enablePrivileges(); err != nil {
		return err
	}
	name := "MinzoDefaultProfile" + strconv.Itoa(os.Getpid())
	pName, _ := windows.UTF16PtrFromString(name)
	pFile, err := windows.UTF16PtrFromString(dir + `\NTUSER.DAT`)
	if err != nil {
		return err
	}
	if rc, _, _ := regLoadKey.Call(uintptr(registry.USERS), uintptr(unsafe.Pointer(pName)), uintptr(unsafe.Pointer(pFile))); rc != 0 {
		if errors.Is(windows.Errno(rc), windows.ERROR_PRIVILEGE_NOT_HELD) || errors.Is(windows.Errno(rc), windows.ERROR_ACCESS_DENIED) {
			return errNoRights
		}
		return fmt.Errorf(`load the default user profile %s\NTUSER.DAT: %w`, dir, windows.Errno(rc))
	}
	defer regUnLoadKey.Call(uintptr(registry.USERS), uintptr(unsafe.Pointer(pName)))
	return fn("the default profile for new users", name)
}

func (winMachine) ProfileDiffs() ([]string, error) {
	var out []string
	err := eachProfile(func(label, prefix string) error {
		n := 0
		for _, sub := range copied {
			src, err := readTree(registry.CURRENT_USER, sub)
			if err != nil {
				return err
			}
			dst, err := readTree(registry.USERS, prefix+`\`+sub)
			if err != nil {
				return err
			}
			n += len(diffValues(src, dst))
		}
		if n > 0 {
			out = append(out, fmt.Sprintf("%s (%d values)", label, n))
		}
		return nil
	})
	return out, err
}

func (winMachine) CopyToProfiles() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("copying the regional settings needs an agent running as administrator")
	}
	return eachProfile(func(_, prefix string) error {
		for _, sub := range copied {
			src, err := readTree(registry.CURRENT_USER, sub)
			if err != nil {
				return err
			}
			dst, err := readTree(registry.USERS, prefix+`\`+sub)
			if err != nil {
				return err
			}
			for _, id := range diffValues(src, dst) {
				rel, name, _ := strings.Cut(id, "\x00")
				path := prefix + `\` + sub
				if rel != "" {
					path += `\` + rel
				}
				if err := setRaw(path, name, src[id]); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// setRaw writes a value byte for byte, whatever its type.
func setRaw(path, name string, v regValue) error {
	k, _, err := registry.CreateKey(registry.USERS, path, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf(`open HKU\%s: %w`, path, err)
	}
	defer k.Close()
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var data *byte
	if len(v.Data) > 0 {
		data = &v.Data[0]
	}
	if rc, _, _ := regSetValueEx.Call(uintptr(k), uintptr(unsafe.Pointer(p)), 0, uintptr(v.Type), uintptr(unsafe.Pointer(data)), uintptr(len(v.Data))); rc != 0 {
		return fmt.Errorf(`write HKU\%s\%s: %w`, path, name, windows.Errno(rc))
	}
	return nil
}
