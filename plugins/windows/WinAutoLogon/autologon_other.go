// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// open exists so the package builds, vets and tests on every OS; the task ships for Windows only.
func open() (winlogon, error) {
	return nil, errors.New("WinAutoLogon runs on Windows agents only")
}
