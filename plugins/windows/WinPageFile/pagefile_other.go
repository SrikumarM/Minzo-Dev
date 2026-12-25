// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherPager exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherPager struct{}

var errWindowsOnly = errors.New("WinPageFile runs on Windows agents only")

func open() pager                                    { return otherPager{} }
func (otherPager) Read() (settings, error)           { return settings{}, errWindowsOnly }
func (otherPager) FixedDrive(string) (bool, error)   { return false, errWindowsOnly }
func (otherPager) SetAutomatic(bool) error           { return errWindowsOnly }
func (otherPager) Create(string, int64, int64) error { return errWindowsOnly }
func (otherPager) Update(string, int64, int64) error { return errWindowsOnly }
func (otherPager) Remove(string) error               { return errWindowsOnly }
func (otherPager) Ready() error                      { return errWindowsOnly }
