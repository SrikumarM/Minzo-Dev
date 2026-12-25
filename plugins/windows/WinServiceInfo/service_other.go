// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// winSystem exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winSystem struct{}

func newSystem() system { return winSystem{} }

var errWindowsOnly = errors.New("WinServiceInfo runs on Windows agents only")

func (winSystem) List() ([]entry, error)   { return nil, errWindowsOnly }
func (winSystem) Read(string) (raw, error) { return raw{}, errWindowsOnly }
