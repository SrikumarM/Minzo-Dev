// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// winMachine exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winMachine struct{}

func newMachine() machine { return winMachine{} }

var errWindowsOnly = errors.New("WinDnsRecordInfo runs on Windows agents only")

func (winMachine) HasRole() (bool, error)                { return false, errWindowsOnly }
func (winMachine) Records(query) (bool, []record, error) { return false, nil, errWindowsOnly }
