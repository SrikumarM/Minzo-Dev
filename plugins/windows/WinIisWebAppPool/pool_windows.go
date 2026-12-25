// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/iis"
)

type winServer struct{}

func open() server { return winServer{} }

func script(code string) winps.Script {
	return winps.Script{Code: code, Module: "IISAdministration",
		Feature: "IIS Management Scripts and Tools (Web-Scripting-Tools on Windows Server, IIS-ManagementScriptingTools on Windows 10 and 11)"}
}

// Role fails when IIS is missing, before PowerShell runs, so the error names the role to install.
func (winServer) Role() error { return iis.Installed() }

func (winServer) Read(name string, attrs []attr) (*pool, error) {
	// applicationHost.config is readable by administrators only, so even checkOnly needs them.
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("reading or changing the IIS configuration needs an agent running as administrator, as only administrators may read applicationHost.config")
	}
	if attrs == nil {
		attrs = []attr{}
	}
	var p pool
	if err := winps.Run(script(readScript), map[string]any{"name": name, "attrs": attrs}, &p); err != nil {
		return nil, fmt.Errorf("read the app pool %s: %w", name, err)
	}
	return &p, nil
}

func (winServer) Apply(op string, args map[string]any) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("reading or changing the IIS configuration needs an agent running as administrator, as only administrators may read applicationHost.config")
	}
	return winps.Run(script(applyScript), map[string]any{"op": op, "args": args}, nil)
}
