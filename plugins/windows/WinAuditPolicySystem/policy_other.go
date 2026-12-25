// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// open exists so the package builds, vets and tests on every OS; the task ships for Windows only.
func open() (policy, error) {
	return nil, errors.New("WinAuditPolicySystem runs on Windows agents only")
}
