// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// winSystem exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type winSystem struct{}

func newSystem() system { return winSystem{} }

func (winSystem) Read(string, string) ([]stored, error) {
	return nil, errors.New("WinCertificateInfo runs on Windows agents only")
}
