// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherServer exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherServer struct{}

var errWindowsOnly = errors.New("WinIisPageOrder runs on Windows agents only")

func open() server                              { return otherServer{} }
func (otherServer) Role() error                 { return errWindowsOnly }
func (otherServer) Read(query) (*state, error)  { return nil, errWindowsOnly }
func (otherServer) Apply(query, []string) error { return errWindowsOnly }
func (otherServer) Ready() error                { return errWindowsOnly }
