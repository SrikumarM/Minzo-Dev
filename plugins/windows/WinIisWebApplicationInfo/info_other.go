// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

// otherServer exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherServer struct{}

func open() server { return otherServer{} }

func (otherServer) Role() error { return errWindowsOnly }

func (otherServer) List() ([]app, error) { return nil, errWindowsOnly }
