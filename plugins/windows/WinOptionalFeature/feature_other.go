// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"

	"minzo.dev/plugins/windows/internal/dism"
)

// open exists so the package builds, vets and tests on every OS; the task ships for Windows only.
func open() (dism.System, error) {
	return nil, errors.New("WinOptionalFeature runs on Windows agents only")
}
