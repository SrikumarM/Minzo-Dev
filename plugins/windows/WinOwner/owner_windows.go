// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winObjects struct{}

func open() objects { return winObjects{} }

// fail names what failed; a refusal says what rights the change needs.
func fail(what string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_INVALID_OWNER) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		return fmt.Errorf("%s: %w (this needs an agent running as administrator, or one that may take ownership of the path)", what, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// Resolve takes a SID string as it is, and reads .\name as this machine's account, as the lookup does not know the dot.
func (winObjects) Resolve(account string) (string, string, error) {
	if strings.HasPrefix(strings.ToUpper(account), "S-1-") {
		sid, err := windows.StringToSid(account)
		if err != nil {
			return "", "", fmt.Errorf("%s is not a valid SID", account)
		}
		return sid.String(), nameOf(sid, sid.String()), nil
	}
	if rest, ok := strings.CutPrefix(account, `.\`); ok {
		host, err := windows.ComputerName()
		if err != nil {
			return "", "", err
		}
		account = host + `\` + rest
	}
	sid, _, _, err := windows.LookupSID("", account)
	if errors.Is(err, windows.ERROR_NONE_MAPPED) {
		return "", "", fmt.Errorf("the account %s is not found", account)
	}
	if err != nil {
		return "", "", fmt.Errorf("look up the account %s: %w", account, err)
	}
	return sid.String(), nameOf(sid, account), nil
}

// nameOf is DOMAIN\name for the log, or def when the SID maps to no account.
func nameOf(sid *windows.SID, def string) string {
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return def
	}
	if domain != "" {
		return domain + `\` + name
	}
	return name
}

func (winObjects) Owner(path string) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", fail("read the owner of "+path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return "", fail("read the owner of "+path, err)
	}
	if owner == nil {
		return "", nil
	}
	return owner.String(), nil
}

// Prepare enables SeTakeOwnershipPrivilege when the token holds it, so an administrator may take paths it
// has no rights on. The token's own user and its groups marked as possible owners need nothing more;
// any other account needs SeRestorePrivilege, enabled here or reported missing.
func (winObjects) Prepare(sid string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return fmt.Errorf("open the agent's access token: %w", err)
	}
	defer token.Close()
	held, err := heldPrivileges(token)
	if err != nil {
		return fmt.Errorf("read the agent's privileges: %w", err)
	}
	if luid, ok := held["SeTakeOwnershipPrivilege"]; ok {
		if err := enable(token, luid); err != nil {
			return err
		}
	}
	if own, err := canOwn(token, sid); err != nil || own {
		return err
	}
	luid, ok := held["SeRestorePrivilege"]
	if !ok {
		return errors.New("making another account than the agent's own the owner needs SeRestorePrivilege, which the agent's account does not hold: run the agent as administrator")
	}
	return enable(token, luid)
}

// canOwn reports whether sid is the token's user or one of its groups that may own objects, such as
// Administrators in an elevated token.
func canOwn(token windows.Token, sid string) (bool, error) {
	tu, err := token.GetTokenUser()
	if err != nil {
		return false, fmt.Errorf("read the agent's account: %w", err)
	}
	if tu.User.Sid.String() == sid {
		return true, nil
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return false, fmt.Errorf("read the agent's groups: %w", err)
	}
	for _, g := range groups.AllGroups() {
		if g.Attributes&windows.SE_GROUP_OWNER != 0 && g.Sid.String() == sid {
			return true, nil
		}
	}
	return false, nil
}

// heldPrivileges maps the names of the privileges the token holds, enabled or not, to their LUIDs.
// AdjustTokenPrivileges reports success for a privilege the token lacks, so this list is the only test.
func heldPrivileges(token windows.Token) (map[string]windows.LUID, error) {
	n := uint32(256)
	var b []byte
	for {
		b = make([]byte, n)
		err := windows.GetTokenInformation(token, windows.TokenPrivileges, &b[0], uint32(len(b)), &n)
		if err == nil {
			break
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER || n <= uint32(len(b)) {
			return nil, err
		}
	}
	held := map[string]windows.LUID{}
	for _, name := range []string{"SeTakeOwnershipPrivilege", "SeRestorePrivilege"} {
		var luid windows.LUID
		if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid) != nil {
			continue
		}
		for _, p := range (*windows.Tokenprivileges)(unsafe.Pointer(&b[0])).AllPrivileges() {
			if p.Luid == luid {
				held[name] = luid
			}
		}
	}
	return held, nil
}

func enable(token windows.Token, luid windows.LUID) error {
	p := windows.Tokenprivileges{PrivilegeCount: 1, Privileges: [1]windows.LUIDAndAttributes{{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}}}
	if err := windows.AdjustTokenPrivileges(token, false, &p, 0, nil, nil); err != nil {
		return fmt.Errorf("enable a privilege of the agent: %w", err)
	}
	return nil
}

func (winObjects) SetOwner(path, sidString string) error {
	sid, err := windows.StringToSid(sidString)
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, sid, nil, nil, nil); err != nil {
		return fail("set the owner of "+path, err)
	}
	return nil
}
