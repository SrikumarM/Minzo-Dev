// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherShares exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherShares struct{}

var errWindowsOnly = errors.New("WinShare runs on Windows agents only")

func open() shares                                                      { return otherShares{} }
func (otherShares) Find(string) ([]share, error)                        { return nil, errWindowsOnly }
func (otherShares) Resolve(string) (member, error)                      { return member{}, errWindowsOnly }
func (otherShares) Create(map[string]any) error                         { return errWindowsOnly }
func (otherShares) Set(string, string, map[string]any) error            { return errWindowsOnly }
func (otherShares) Access(string, string, string, string, string) error { return errWindowsOnly }
func (otherShares) Remove(string, string) error                         { return errWindowsOnly }
func (otherShares) Ready() error                                        { return errWindowsOnly }
