// SPDX-License-Identifier: Apache-2.0

//go:build windows

package iis

import (
	"errors"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/role"
)

// Script runs code with the IISAdministration module, naming what to install when it is missing.
func Script(code string) winps.Script {
	return winps.Script{Code: code, Module: "IISAdministration", Feature: scriptingTools}
}

// Installed fails with NotInstalled when IIS is not installed: there is no W3SVC service.
func Installed() error { return role.Check("W3SVC", NotInstalled) }

// Ready fails when IIS is not installed, then when the agent is not elevated: applicationHost.config is
// readable by administrators only, so even a read needs one.
func Ready() error {
	if err := Installed(); err != nil {
		return err
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New(needsAdmin)
	}
	return nil
}
