// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

var errWindowsOnly = errors.New("WinHttpProxy runs on Windows agents only")

// noWinHTTP exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type noWinHTTP struct{}

func open() winhttp { return noWinHTTP{} }

func (noWinHTTP) Get() (setting, error) { return setting{}, errWindowsOnly }
func (noWinHTTP) IE() (setting, error)  { return setting{}, errWindowsOnly }
func (noWinHTTP) Set(setting) error     { return errWindowsOnly }
func (noWinHTTP) Ready() error          { return errWindowsOnly }
