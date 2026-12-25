// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherServer exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherServer struct{}

var errWindowsOnly = errors.New("WinDhcpLease runs on Windows agents only")

func open() server                                       { return otherServer{} }
func (otherServer) Role() error                          { return errWindowsOnly }
func (otherServer) Find(string, string) ([]entry, error) { return nil, errWindowsOnly }
func (otherServer) Apply(string, map[string]any) error   { return errWindowsOnly }
func (otherServer) Ready() error                         { return errWindowsOnly }
