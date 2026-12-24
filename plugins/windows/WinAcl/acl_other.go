// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherObjects exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherObjects struct{}

var errWindowsOnly = errors.New("WinAcl runs on Windows agents only")

func open() objects { return otherObjects{} }

func (otherObjects) Resolve(string) (string, string, error) { return "", "", errWindowsOnly }
func (otherObjects) Get(string) (security, error)           { return security{}, errWindowsOnly }
func (otherObjects) SetDACL(string, []ace, bool) error      { return errWindowsOnly }
func (otherObjects) SetOwner(string, string) error          { return errWindowsOnly }
