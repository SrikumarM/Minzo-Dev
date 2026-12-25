// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Compression formats FSCTL_SET_COMPRESSION takes.
const (
	formatNone    uint16 = 0
	formatDefault uint16 = 1
)

type winFiles struct{}

func open() files { return winFiles{} }

// fail names what failed; a refusal says what rights the change needs.
func fail(what string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%s: %w (this needs an agent that may write the path, such as one running as administrator)", what, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (winFiles) Supported(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return fail("find the volume of "+path, err)
	}
	var flags uint32
	fsName := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, &flags, &fsName[0], uint32(len(fsName))); err != nil {
		return fail("read the volume of "+path, err)
	}
	if flags&windows.FILE_FILE_COMPRESSION == 0 {
		return fmt.Errorf("the volume %s holding %s is %s, which cannot compress files; NTFS can",
			windows.UTF16ToString(root), path, windows.UTF16ToString(fsName))
	}
	return nil
}

func attributes(path string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return 0, fail("read the attributes of "+path, err)
	}
	return a, nil
}

func (winFiles) Compressed(path string) (bool, error) {
	a, err := attributes(path)
	return a&windows.FILE_ATTRIBUTE_COMPRESSED != 0, err
}

// SetCompressed opens the path itself, never a link's target, with the read and write access the control
// code needs. A read-only file refuses write access, so its read-only mark is lifted for the change and
// put back after.
func (winFiles) SetCompressed(path string, on bool) (err error) {
	what := "compress " + path
	format := formatDefault
	if !on {
		what, format = "uncompress "+path, formatNone
	}
	a, err := attributes(path)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if a&windows.FILE_ATTRIBUTE_READONLY != 0 && a&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		if err := windows.SetFileAttributes(p, a&^windows.FILE_ATTRIBUTE_READONLY); err != nil {
			return fail(what, err)
		}
		defer func() {
			if e := windows.SetFileAttributes(p, a&^windows.FILE_ATTRIBUTE_COMPRESSED); e != nil && err == nil {
				err = fail("put back the read-only mark of "+path, e)
			}
		}()
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(what, err)
	}
	defer windows.CloseHandle(h)
	var n uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_COMPRESSION, (*byte)(unsafe.Pointer(&format)), 2, nil, 0, &n, nil); err != nil {
		return fail(what, err)
	}
	return nil
}
