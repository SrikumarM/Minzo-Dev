// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherShell exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherShell struct{}

func open() shell { return otherShell{} }

func (otherShell) Run(string, []string, string, []byte) ([]byte, []byte, int, error) {
	return nil, nil, -1, errors.New("WinPowershell runs on Windows agents only")
}
