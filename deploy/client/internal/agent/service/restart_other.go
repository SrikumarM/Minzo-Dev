// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !windows

package service

import "errors"

var errCannotRestart = errors.New("restarting the machine is supported only on Linux and Windows agents")

// CanRestart refuses: only Linux and Windows agents restart their machine.
func CanRestart() error { return errCannotRestart }

// RestartMachine refuses, as CanRestart does.
func RestartMachine(string) error { return errCannotRestart }
