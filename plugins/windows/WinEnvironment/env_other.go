// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// open and broadcast exist so the package builds, vets and tests on every OS; the task ships for Windows only.
func open(string, bool) (envStore, error) {
	return nil, errors.New("WinEnvironment runs on Windows agents only")
}

func broadcast() error { return nil }
