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
	return winps.Script{Code: code, Module: "DhcpServer", Feature: "DHCP Server Tools (RSAT-DHCP)"}
}

// Role checks for the DHCP Server service: on a client with the admin tools the module exists, but no server answers.
func (winServer) Role() error { return role.Needs("DHCPServer", "the DHCP Server role") }

func (winServer) Find(ip, mac string) ([]entry, error) {
	var found []entry
	if err := winps.Run(script(findScript), map[string]string{"ip": ip, "mac": mac}, &found); err != nil {
		return nil, fmt.Errorf("read the DHCP leases and reservations: %w", err)
	}
	return found, nil
}

func (winServer) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing DHCP leases and reservations needs an agent running as administrator")
	}
	return nil
}

func (winServer) Apply(cmdlet string, args map[string]any) error {
	return winps.Run(script(applyScript), map[string]any{"cmdlet": cmdlet, "args": args}, nil)
}
