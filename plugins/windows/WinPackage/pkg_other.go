// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherMachine exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherMachine struct{}

var errWindowsOnly = errors.New("WinPackage runs on Windows agents only")

func open() machine                                      { return otherMachine{} }
func (otherMachine) Find(string, string) (*entry, error) { return nil, errWindowsOnly }
func (otherMachine) Exec(command) (int, error)           { return 0, errWindowsOnly }
func (otherMachine) Appx(string, string) error           { return errWindowsOnly }
func (otherMachine) Service(string) (bool, error)        { return false, errWindowsOnly }
func (otherMachine) FileVersion(string) (string, error)  { return "", errWindowsOnly }
func (otherMachine) Ready() error                        { return errWindowsOnly }
