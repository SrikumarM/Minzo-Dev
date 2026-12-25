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

// Role fails when IIS is missing, before PowerShell runs, so the error names the role to install.
func (winServer) Role() error { return iis.Installed() }

func (winServer) Sites(name string) ([]site, error) {
	// applicationHost.config is readable by administrators only.
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("reading or changing the IIS configuration needs an agent running as administrator, as only administrators may read applicationHost.config")
	}
	var out struct {
		Sites []site `json:"sites"`
	}
	s := winps.Script{Code: sitesScript, Module: "IISAdministration",
		Feature: "IIS Management Scripts and Tools (Web-Scripting-Tools on Windows Server, IIS-ManagementScriptingTools on Windows 10 and 11)"}
	if err := winps.Run(s, map[string]string{"name": name}, &out); err != nil {
		return nil, fmt.Errorf("list the sites: %w", err)
	}
	return out.Sites, nil
}
