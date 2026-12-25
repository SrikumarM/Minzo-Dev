// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"encoding/json"
	"errors"
)

// otherServer exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherServer struct{}

var errWindowsOnly = errors.New("WinIisWebAppPoolInfo runs on Windows agents only")

func open() server { return otherServer{} }

func (otherServer) Role() error { return errWindowsOnly }

func (otherServer) Pools(string) ([]json.RawMessage, error) { return nil, errWindowsOnly }
