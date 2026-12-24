// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// sys exists so the package builds, vets and tests on every OS; the task ships for Windows only.
var sys system = otherSystem{}

type otherSystem struct{}

var errWindowsOnly = errors.New("WinCertificate runs on Windows agents only")

func (otherSystem) ReadPFX([]byte, string) ([]pfxCert, error) { return nil, errWindowsOnly }
func (otherSystem) Open(string, string, bool) (store, error)  { return nil, errWindowsOnly }
