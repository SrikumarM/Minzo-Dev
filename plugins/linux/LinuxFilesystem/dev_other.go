// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "errors"

// statDevice exists so the package builds, vets and tests on every OS; the task ships for Linux only.
func statDevice(string) (devInfo, error) {
	return devInfo{}, errors.New("LinuxFilesystem runs on Linux agents only")
}
