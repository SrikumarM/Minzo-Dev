// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/role"
)

type winServer struct{}

func open() server { return winServer{} }

func script(code string) winps.Script {
	return winps.Script{Code: code, Module: "IISAdministration", Feature: "IIS Management Scripts and Tools (Web-Scripting-Tools)"}
}

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// Role fails with a plain message when IIS is not installed: its web service W3SVC is missing.
func (winServer) Role() error {
	return role.Check("W3SVC", "IIS is not installed on this machine (there is no W3SVC service): install the Web Server (IIS) role (Web-Server) with IIS Management Scripts and Tools (Web-Scripting-Tools), or run the step on an agent on an IIS server")
}

func (winServer) Read(q query) (*state, error) {
	var st *state
	if err := winps.Run(script(readScript), q, &st); err != nil {
		if !elevated() {
			return nil, fmt.Errorf("read the IIS configuration (reading applicationHost.config needs an agent running as administrator): %w", err)
		}
		return nil, fmt.Errorf("read the IIS configuration: %w", err)
	}
	return st, nil
}

func (winServer) Ready() error {
	if !elevated() {
		return errors.New("changing the IIS configuration needs an agent running as administrator")
	}
	return nil
}

func (winServer) Apply(q query, files []string) error {
	return winps.Run(script(applyScript), struct {
		query
		Files []string `json:"files"`
	}{q, files}, nil)
}
