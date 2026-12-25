// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"
	"time"
)

// open exists so the package builds, vets and tests on every OS; the task ships for Windows only.
func open(string, time.Duration, bool) (service, error) {
	return nil, errors.New("WinService runs on Windows agents only")
}

func create(string, config, string, string) error {
	return errors.New("WinService runs on Windows agents only")
}
