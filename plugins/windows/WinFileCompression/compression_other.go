// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherFiles exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherFiles struct{}

var errWindowsOnly = errors.New("WinFileCompression runs on Windows agents only")

func open() files { return otherFiles{} }

func (otherFiles) Supported(string) error           { return errWindowsOnly }
func (otherFiles) Compressed(string) (bool, error)  { return false, errWindowsOnly }
func (otherFiles) SetCompressed(string, bool) error { return errWindowsOnly }
