// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// winAttrs exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winAttrs struct{}

var errWindowsOnly = errors.New("WinFile runs on Windows agents only")

func (winAttrs) Get(string) (bool, bool, error) { return false, false, errWindowsOnly }
func (winAttrs) Set(string, bool, bool) error   { return errWindowsOnly }
