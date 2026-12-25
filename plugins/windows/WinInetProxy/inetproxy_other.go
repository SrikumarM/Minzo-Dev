// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

var errWindowsOnly = errors.New("WinInetProxy runs on Windows agents only")

// noInet exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type noInet struct{}

func open() inet { return noInet{} }

func (noInet) Connections() ([]string, error) { return nil, errWindowsOnly }
func (noInet) Get(string) (setting, error)    { return setting{}, errWindowsOnly }
func (noInet) Set(string, setting) error      { return errWindowsOnly }
func (noInet) Ready() error                   { return errWindowsOnly }
