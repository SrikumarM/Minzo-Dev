// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherAgent exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherAgent struct{}

func open() agent { return otherAgent{} }

func (otherAgent) Elevated() bool { return false }

func (otherAgent) Search(string) (found, error) {
	return found{}, errors.New("WinUpdates runs on Windows agents only")
}

func (otherAgent) Apply(string, []string, bool) (applied, error) {
	return applied{}, errors.New("WinUpdates runs on Windows agents only")
}
