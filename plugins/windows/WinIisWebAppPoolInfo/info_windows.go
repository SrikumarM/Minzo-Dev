// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/iis"
)

type winServer struct{}

func open() server { return winServer{} }

// Role fails when IIS is missing, before PowerShell runs, so the error names the role to install.
func (winServer) Role() error { return iis.Installed() }

func (winServer) Pools(name string) ([]json.RawMessage, error) {
	// applicationHost.config is readable by administrators only.
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("reading or changing the IIS configuration needs an agent running as administrator, as only administrators may read applicationHost.config")
	}
	var out struct {
		Pools []json.RawMessage `json:"pools"`
	}
	s := winps.Script{Code: poolsScript, Module: "IISAdministration",
		Feature: "IIS Management Scripts and Tools (Web-Scripting-Tools on Windows Server, IIS-ManagementScriptingTools on Windows 10 and 11)"}
	if err := winps.Run(s, map[string]string{"name": name}, &out); err != nil {
		return nil, fmt.Errorf("list the app pools: %w", err)
	}
	return out.Pools, nil
}
