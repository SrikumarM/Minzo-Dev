// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"
	"io"
)

// winSystem exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winSystem struct{}

func newWinSystem() winSystem { return winSystem{} }

var errWindowsOnly = errors.New("WinFind runs on Windows agents only")

func (winSystem) Lstat(string) (entry, error)        { return entry{}, errWindowsOnly }
func (winSystem) ReadDir(string) ([]entry, error)    { return nil, errWindowsOnly }
func (winSystem) Readlink(string) (string, error)    { return "", errWindowsOnly }
func (winSystem) Real(string) (string, error)        { return "", errWindowsOnly }
func (winSystem) Owner(string) (string, error)       { return "", errWindowsOnly }
func (winSystem) Open(string) (io.ReadCloser, error) { return nil, errWindowsOnly }
