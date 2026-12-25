// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/cmdline"
)

// otherSystem exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherSystem struct{}

var errWindowsOnly = errors.New("WinCommand runs on Windows agents only")

func open() cmdline.System { return otherSystem{} }

func (otherSystem) Run(*task.Run, cmdrun.Cmd) (cmdrun.Result, error) {
	return cmdrun.Result{RC: -1}, errWindowsOnly
}
func (otherSystem) IsDir(string) (bool, error)            { return false, errWindowsOnly }
func (otherSystem) LookPath(string) (string, error)       { return "", errWindowsOnly }
func (otherSystem) Decode(uint32, []byte) (string, error) { return "", errWindowsOnly }
