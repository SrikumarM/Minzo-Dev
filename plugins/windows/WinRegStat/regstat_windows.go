// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var hives = map[string]registry.Key{"HKLM": registry.LOCAL_MACHINE, "HKCU": registry.CURRENT_USER,
	"HKCR": registry.CLASSES_ROOT, "HKU": registry.USERS, "HKCC": registry.CURRENT_CONFIG}

type winReader struct{}

func (winReader) ReadKey(hive, path string) (*key, error) {
	k, err := registry.OpenKey(hives[hive], path, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, denied(err)
	}
	defer k.Close()
	var out key
	if out.Subkeys, err = k.ReadSubKeyNames(-1); err != nil {
		return nil, fmt.Errorf("list the subkeys: %w", denied(err))
	}
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return nil, fmt.Errorf("list the values: %w", denied(err))
	}
	for _, n := range names {
		// A value can grow between the size query and the read, so ask again while the buffer is short.
		buf := make([]byte, 256)
		for {
			size, typ, err := k.GetValue(n, buf)
			if errors.Is(err, registry.ErrShortBuffer) {
				buf = make([]byte, size)
				continue
			}
			if errors.Is(err, registry.ErrNotExist) {
				break // removed since it was listed
			}
			if err != nil {
				return nil, fmt.Errorf("read the value %s: %w", displayName(n), denied(err))
			}
			out.Values = append(out.Values, value{Name: n, Type: typ, Data: buf[:size]})
			break
		}
	}
	return &out, nil
}

func denied(err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%w (the agent's account may not read this key; an agent running as administrator can read most keys)", err)
	}
	return err
}
