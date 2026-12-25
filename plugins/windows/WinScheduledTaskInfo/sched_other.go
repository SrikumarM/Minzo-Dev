// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// winSystem exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winSystem struct{}

func newSystem() system { return winSystem{} }

func (winSystem) Read(string, string) (folder, error) {
	return folder{}, errors.New("WinScheduledTaskInfo runs on Windows agents only")
}
