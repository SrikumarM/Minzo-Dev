// SPDX-License-Identifier: Apache-2.0

//go:build windows

package textfile

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// keepSecurity gives path the owner, group and DACL of from. A protected DACL stays protected, so the
// folder's permissions are not added to it; an inherited one takes the folder's, which is the same folder.
// The warning says the owner could not be kept.
// shortcut: the SACL (audit) and the integrity label are not kept, as they need SeSecurityPrivilege; copy
// them if a user asks.
func keepSecurity(path, from string) (warning string, err error) {
	const ownerGroup = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION
	sd, err := windows.GetNamedSecurityInfo(from, windows.SE_FILE_OBJECT, ownerGroup|windows.DACL_SECURITY_INFORMATION)
	if errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		return "", nil // a volume without permissions, such as FAT: nothing to keep
	}
	if err != nil {
		return "", err
	}
	dacl, _, err := sd.DACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return "", nil // no DACL at all: nothing to keep
	}
	if err != nil {
		return "", err
	}
	ctl, _, err := sd.Control()
	if err != nil {
		return "", err
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if ctl&windows.SE_DACL_PROTECTED != 0 {
		info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	owner, _, _ := sd.Owner()
	group, _, _ := sd.Group()
	cur, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, ownerGroup)
	if err != nil {
		return "", err
	}
	curOwner, _, _ := cur.Owner()
	curGroup, _, _ := cur.Group()
	if owner == nil || group == nil || curOwner == nil || curGroup == nil || owner.Equals(curOwner) && group.Equals(curGroup) {
		return "", windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info|ownerGroup, owner, group, dacl, nil)
	if err == nil {
		return "", nil
	}
	// Windows lets an account set as owner only itself or a group it owns, unless it holds SeRestorePrivilege.
	// The DACL is what decides who can read the file, so keep that and say the owner changed.
	// shortcut: SeRestorePrivilege is not turned on; turn it on if agents as SYSTEM must keep other owners.
	if err2 := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err2 != nil {
		return "", err2
	}
	return fmt.Sprintf("%s keeps its permissions but its owner %s is now the agent's account: %v", from, owner, err), nil
}

// releaseSecurity gives path an empty DACL that inherits from its folder again, so a temporary file whose
// copied DACL lacks DELETE can still be removed. Best effort.
func releaseSecurity(path string) {
	if acl, err := windows.ACLFromEntries(nil, nil); err == nil {
		windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	}
}
