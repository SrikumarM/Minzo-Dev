// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherCopier exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherCopier struct{}

var errWindowsOnly = errors.New("WinRobocopy runs on Windows agents only")

func open() copier                                         { return otherCopier{} }
func (otherCopier) Stat(string) (bool, bool, error)        { return false, false, errWindowsOnly }
func (otherCopier) Robocopy([]string) (int, string, error) { return 0, "", errWindowsOnly }
