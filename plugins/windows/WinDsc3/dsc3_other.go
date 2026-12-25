// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"

	"minzo.dev/plugins/internal/cmdrun"
)

// otherRunner exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherRunner struct{}

func open() runner { return otherRunner{} }

func (otherRunner) LookPath(string) (string, error) {
	return "", errors.New("WinDsc3 runs on Windows agents only")
}

func (otherRunner) Run(cmdrun.Cmd) (cmdrun.Result, error) {
	return cmdrun.Result{RC: -1}, errors.New("WinDsc3 runs on Windows agents only")
}
