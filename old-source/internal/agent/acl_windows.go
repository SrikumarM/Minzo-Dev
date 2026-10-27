// SPDX-License-Identifier: Apache-2.0

//go:build windows

package agent

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// createPrivate creates path with CredentialsSDDL in place from the start, so the secret is
// never readable by other users, even for a moment.
func createPrivate(path string) (*os.File, error) {
	sd, err := windows.SecurityDescriptorFromString(CredentialsSDDL)
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// secureDir makes Administrators the owner of dir and replaces its DACL with FolderSDDL's
// protected, inherited one, also when dir existed already, so a user who created it cannot
// change what the service reads (KTD11).
func secureDir(dir string) error {
	sd, err := windows.SecurityDescriptorFromString(FolderSDDL)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)
}

// giveToServiceUser does nothing on Windows: the service runs as LocalSystem, which the
// descriptors already admit.
func giveToServiceUser(...string) error { return nil }
