// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// open exists so the package builds, vets and tests on every OS; the task ships for Windows only.
func open(string, string, bool) (store, error) {
	return nil, errors.New("WinRegistry runs on Windows agents only")
}

func loadHiveFile(string, string) (func() error, error) {
	return nil, errors.New("WinRegistry runs on Windows agents only")
}
