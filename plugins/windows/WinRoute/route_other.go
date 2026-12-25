// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

var errWindowsOnly = errors.New("WinRoute runs on Windows agents only")

// noRoutes exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type noRoutes struct{}

func open() routes { return noRoutes{} }

func (noRoutes) List() ([]route, error) { return nil, errWindowsOnly }
func (noRoutes) Add(route) error        { return errWindowsOnly }
func (noRoutes) Delete(route) error     { return errWindowsOnly }
func (noRoutes) Ready() error           { return errWindowsOnly }
