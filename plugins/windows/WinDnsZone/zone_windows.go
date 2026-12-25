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
	return winps.Script{Code: code, Module: "DnsServer", Feature: "DNS Server Tools (RSAT-DNS-Server)"}
}

// Role checks for the DNS service: on a client with the admin tools the module exists, but no server answers.
func (winServer) Role() error { return role.Needs("DNS", "the DNS Server role") }

func (winServer) Zone(name string) (*zone, error) {
	var z *zone
	if err := winps.Run(script(readScript), map[string]string{"name": name}, &z); err != nil {
		return nil, fmt.Errorf("read the zone %s: %w", name, err)
	}
	return z, nil
}

func (winServer) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing DNS zones needs an agent running as administrator")
	}
	return nil
}

func (winServer) Apply(cmdlet string, args map[string]any) error {
	return winps.Run(script(applyScript), map[string]any{"cmdlet": cmdlet, "args": args}, nil)
}
