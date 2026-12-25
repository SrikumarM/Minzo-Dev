// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"fmt"
	"strings"

	"minzo.dev/plugins/internal/winps"
)

// The scripts are constants; the profile name and values reach them only as winps parameters. Both read and
// write the local (persistent) store, so NotConfigured reads back as written and a second run changes nothing.
const (
	readScript = `$result = @(Get-NetFirewallProfile -PolicyStore PersistentStore | ForEach-Object {
  [pscustomobject]@{ name = [string]$_.Name; enabled = [string]$_.Enabled
    inbound = [string]$_.DefaultInboundAction; outbound = [string]$_.DefaultOutboundAction }
})`
	setScript = `$p = @{ Name = [string]$params.name; PolicyStore = 'PersistentStore' }
foreach ($x in $params.set.psobject.Properties) { $p[[string]$x.Name] = [string]$x.Value }
Set-NetFirewallProfile @p`
)

type winFirewall struct{}

func open() (firewall, error) { return winFirewall{}, nil }

func (winFirewall) Profiles() ([]profile, error) {
	var out []profile
	if err := winps.Run(winps.Script{Module: "NetSecurity", Code: readScript}, nil, &out); err != nil {
		return nil, fmt.Errorf("read the firewall profiles: %w", err)
	}
	return out, nil
}

func (winFirewall) Set(name string, set map[string]string) error {
	err := winps.Run(winps.Script{Module: "NetSecurity", Code: setScript}, map[string]any{"name": name, "set": set}, nil)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "access") {
		return fmt.Errorf("%w (changing the firewall needs an agent running as administrator)", err)
	}
	return err
}
