// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// winAttrs exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winAttrs struct{}

var errWindowsOnly = errors.New("WinLineInFile runs on Windows agents only")

func (winAttrs) Get(string) (uint32, error) { return 0, errWindowsOnly }
func (winAttrs) Add(string, uint32) error   { return errWindowsOnly }
