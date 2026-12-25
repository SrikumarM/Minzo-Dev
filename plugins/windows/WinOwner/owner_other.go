// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherObjects exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherObjects struct{}

var errWindowsOnly = errors.New("WinOwner runs on Windows agents only")

func open() objects { return otherObjects{} }

func (otherObjects) Resolve(string) (string, string, error) { return "", "", errWindowsOnly }
func (otherObjects) Owner(string) (string, error)           { return "", errWindowsOnly }
func (otherObjects) Prepare(string) error                   { return errWindowsOnly }
func (otherObjects) SetOwner(string, string) error          { return errWindowsOnly }
