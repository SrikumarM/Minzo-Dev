// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "golang.org/x/sys/windows"

type winAttrs struct{}

// settable are the attributes SetFileAttributes accepts; the rest, such as compressed, it does not set.
const settable = windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM |
	windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_TEMPORARY | windows.FILE_ATTRIBUTE_OFFLINE |
	windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED

func (winAttrs) Get(path string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.GetFileAttributes(p)
}

func (w winAttrs) Add(path string, bits uint32) error {
	a, err := w.Get(path)
	if err != nil {
		return err
	}
	p, _ := windows.UTF16PtrFromString(path)
	return windows.SetFileAttributes(p, a&settable|bits)
}
