// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherDsc exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherDsc struct{}

func open() dsc { return otherDsc{} }

func (otherDsc) Invoke(request) (result, error) {
	return result{}, errors.New("WinDsc runs on Windows agents only")
}
func (otherDsc) Ready() error { return errors.New("WinDsc runs on Windows agents only") }
