// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherScheduler exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherScheduler struct{}

var errWindowsOnly = errors.New("WinScheduledTask runs on Windows agents only")

func open() scheduler                                                  { return otherScheduler{} }
func (otherScheduler) Get(string, string) (*current, error)            { return nil, errWindowsOnly }
func (otherScheduler) Save(string, string, bool, change, string) error { return errWindowsOnly }
func (otherScheduler) Remove(string, string) error                     { return errWindowsOnly }
func (otherScheduler) Ready() error                                    { return errWindowsOnly }
