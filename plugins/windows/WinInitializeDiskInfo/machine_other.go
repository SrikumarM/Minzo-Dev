// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"encoding/json"
	"errors"
)

// winMachine exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winMachine struct{}

func newMachine() machine { return winMachine{} }

func (winMachine) Disks() ([]json.RawMessage, error) {
	return nil, errors.New("WinInitializeDiskInfo runs on Windows agents only")
}
