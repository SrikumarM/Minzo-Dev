// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

type winReader struct{}

const view = registry.WOW64_64KEY

func (winReader) KeyExists(path string) (bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|view)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	k.Close()
	return true, nil
}

func (winReader) Value(path, name string) (value, bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|view)
	if errors.Is(err, registry.ErrNotExist) {
		return value{}, false, nil
	}
	if err != nil {
		return value{}, false, err
	}
	defer k.Close()
	buf := make([]byte, 512)
	for {
		n, typ, err := k.GetValue(name, buf)
		switch {
		case errors.Is(err, registry.ErrShortBuffer):
			buf = make([]byte, n) // the value grew; read it again in full
		case errors.Is(err, registry.ErrNotExist):
			return value{}, false, nil
		case err != nil:
			return value{}, false, err
		default:
			return value{typ, buf[:n]}, true, nil
		}
	}
}
