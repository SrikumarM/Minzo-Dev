// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"
	"io"
)

// winSystem exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winSystem struct{}

var errWindowsOnly = errors.New("WinStat runs on Windows agents only")

func (winSystem) Lstat(string) (entry, error)            { return entry{}, errWindowsOnly }
func (winSystem) Stat(string) (entry, error)             { return entry{}, errWindowsOnly }
func (winSystem) Readlink(string) (string, error)        { return "", errWindowsOnly }
func (winSystem) Open(string) (io.ReadCloser, error)     { return nil, errWindowsOnly }
func (winSystem) Owner(string) (string, error)           { return "", errWindowsOnly }
func (winSystem) Version(string) (string, string, error) { return "", "", errWindowsOnly }
func (winSystem) Resolve(string) (string, error)         { return "", errWindowsOnly }
func (winSystem) DirSize(string) (int64, error)          { return 0, errWindowsOnly }
