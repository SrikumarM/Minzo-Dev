// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"minzo.dev/plugins/windows/internal/token"
)

const profileList = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`

var (
	userenv       = windows.NewLazySystemDLL("userenv.dll")
	createProfile = userenv.NewProc("CreateProfile")
	deleteProfile = userenv.NewProc("DeleteProfileW")
)

// HRESULTs CreateProfile returns.
const (
	hrAlreadyExists = 0x800700B7 // HRESULT_FROM_WIN32(ERROR_ALREADY_EXISTS)
	hrAccessDenied  = 0x80070005
)

type userProfiles struct{}

func open() (profiles, error) { return userProfiles{}, nil }

func adminErr(err error, format string, a ...any) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf(format+": %w (this needs an agent running as administrator)", append(a, err)...)
	}
	return fmt.Errorf(format+": %w", append(a, err)...)
}

// Resolve takes a name, .\name for this machine, or a security id (also as *S-1-...).
func (userProfiles) Resolve(username string) (account, error) {
	if s := strings.TrimPrefix(username, "*"); strings.HasPrefix(strings.ToUpper(s), "S-1-") {
		sid, err := windows.StringToSid(s)
		if err != nil {
			return account{}, fmt.Errorf("%s is not a valid security id", username)
		}
		name, domain, use, err := sid.LookupAccount("")
		if err != nil || name == "" {
			return account{SID: sid.String(), Name: sid.String()}, nil // a deleted account
		}
		return account{sid.String(), join(domain, name), true, use == windows.SidTypeUser}, nil
	}
	if rest, ok := strings.CutPrefix(username, `.\`); ok {
		host, err := windows.ComputerName()
		if err != nil {
			return account{}, err
		}
		username = host + `\` + rest
	}
	sid, _, use, err := windows.LookupSID("", username)
	if errors.Is(err, windows.ERROR_NONE_MAPPED) {
		return account{}, fmt.Errorf("the account %s is not found", username)
	}
	if err != nil {
		return account{}, fmt.Errorf("look up the account %s: %w", username, err)
	}
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		name, domain = username, ""
	}
	return account{sid.String(), join(domain, name), true, use == windows.SidTypeUser}, nil
}

func join(domain, name string) string {
	if domain == "" {
		return name
	}
	return domain + `\` + name
}

// List reads ProfileList; a key with .bak at the end, left by a broken profile, is not a profile.
func (userProfiles) List() ([]profile, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileList, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil, adminErr(err, "read the profile list")
	}
	defer k.Close()
	sids, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil, adminErr(err, "read the profile list")
	}
	var out []profile
	for _, s := range sids {
		if !strings.HasPrefix(s, "S-1-") || strings.Contains(s, ".") {
			continue
		}
		sk, err := registry.OpenKey(k, s, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path := expanded(sk, "ProfileImagePath")
		sk.Close()
		out = append(out, profile{s, path})
	}
	return out, nil
}

func expanded(k registry.Key, name string) string {
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	if x, err := registry.ExpandString(v); err == nil {
		return x
	}
	return v
}

func (userProfiles) Dir() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileList, registry.QUERY_VALUE)
	if err != nil {
		return "", adminErr(err, "read the profiles folder")
	}
	defer k.Close()
	d := strings.TrimRight(expanded(k, "ProfilesDirectory"), `\`)
	if d == "" {
		return "", errors.New("read the profiles folder: ProfilesDirectory is not set")
	}
	return d, nil
}

// Loaded reports a profile whose registry hive is loaded under HKEY_USERS.
func (userProfiles) Loaded(sid string) (bool, error) {
	k, err := registry.OpenKey(registry.USERS, sid, registry.QUERY_VALUE)
	if err == nil {
		k.Close()
		return true, nil
	}
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return true, nil // a hive we may not open is there, so it counts as loaded
}

func (userProfiles) Self() (string, error) { return token.User() }

func (p userProfiles) Create(sid, name string) (string, error) {
	sidp, err := windows.UTF16PtrFromString(sid)
	if err != nil {
		return "", err
	}
	namep, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_PATH)
	hr, _, _ := createProfile.Call(uintptr(unsafe.Pointer(sidp)), uintptr(unsafe.Pointer(namep)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	switch uint32(hr) {
	case 0:
		return windows.UTF16ToString(buf), nil
	case hrAlreadyExists:
		list, err := p.List()
		for _, x := range list {
			if strings.EqualFold(x.SID, sid) {
				return x.Path, nil
			}
		}
		return "", fmt.Errorf("create the profile of %s: it already exists, but is not listed (%v)", sid, err)
	case hrAccessDenied:
		return "", fmt.Errorf("create the profile of %s: access is denied (this needs an agent running as administrator)", sid)
	}
	return "", fmt.Errorf("create the profile of %s: error 0x%08X", sid, uint32(hr))
}

func (userProfiles) Delete(sid string) error {
	sidp, err := windows.UTF16PtrFromString(sid)
	if err != nil {
		return err
	}
	ok, _, err := deleteProfile.Call(uintptr(unsafe.Pointer(sidp)), 0, 0)
	if ok == 0 {
		return adminErr(err, "remove the profile of %s", sid)
	}
	return nil
}
