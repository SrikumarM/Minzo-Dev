// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "golang.org/x/sys/windows"

type winAttrs struct{}

// kept are the other attributes SetFileAttributes accepts; the rest, such as folder or compressed, it ignores.
const kept = windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_TEMPORARY |
	windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED

func get(path string) (*uint16, uint32, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, 0, err
	}
	a, err := windows.GetFileAttributes(p)
	return p, a, err
}

func (winAttrs) Get(path string) (bool, bool, error) {
	_, a, err := get(path)
	return a&windows.FILE_ATTRIBUTE_READONLY != 0, a&windows.FILE_ATTRIBUTE_HIDDEN != 0, err
}

func (winAttrs) Set(path string, readonly, hidden bool) error {
	p, a, err := get(path)
	if err != nil {
		return err
	}
	a &= kept
	if readonly {
		a |= windows.FILE_ATTRIBUTE_READONLY
	}
	if hidden {
		a |= windows.FILE_ATTRIBUTE_HIDDEN
	}
	if a == 0 {
		a = windows.FILE_ATTRIBUTE_NORMAL // how Windows names "no attributes"
	}
	return windows.SetFileAttributes(p, a)
}
