// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// listConns exists so the package builds and tests on every OS; the task ships for Windows only.
func listConns(int) ([]conn, error) { return nil, errors.New("WinWaitFor runs on Windows agents only") }
