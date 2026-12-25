// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherStorage exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherStorage struct{}

var errWindowsOnly = errors.New("WinFormat runs on Windows agents only")

func open() storage                                        { return otherStorage{} }
func (otherStorage) Volumes() ([]volume, error)            { return nil, errWindowsOnly }
func (otherStorage) Protected() (map[string]string, error) { return nil, errWindowsOnly }
func (otherStorage) Elevated() bool                        { return false }
func (otherStorage) Format(volume, formatting) error       { return errWindowsOnly }
func (otherStorage) SetLabel(volume, string) error         { return errWindowsOnly }
