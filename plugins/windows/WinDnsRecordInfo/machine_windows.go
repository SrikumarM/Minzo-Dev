// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
)

type winMachine struct{}

func newMachine() machine { return winMachine{} }

// HasRole opens the DNS Server service with no rights to spare: access denied still means it exists. A
// client with only the DNS management tools has the DnsServer module but not this service.
func (winMachine) HasRole() (bool, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, fmt.Errorf("open the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr("DNS"), windows.SERVICE_QUERY_STATUS)
	switch {
	case err == nil:
		windows.CloseServiceHandle(h)
		return true, nil
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return true, nil
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return false, nil
	}
	return false, fmt.Errorf("open the DNS service: %w", err)
}

// Records runs recordScript; reading a zone needs an account the DNS server lets read it.
func (winMachine) Records(q query) (bool, []record, error) {
	var res struct {
		ZoneFound bool     `json:"zoneFound"`
		Records   []record `json:"records"`
	}
	err := winps.Run(winps.Script{Module: "DnsServer", Feature: "DNS Server Tools (RSAT-DNS-Server)", Code: recordScript}, q, &res)
	return res.ZoneFound, res.Records, err
}
