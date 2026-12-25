// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
)

// rulesScript reads the rules through the firewall's COM object, which lists about a thousand rules in a
// second or two; Get-NetFirewallRule with its filter cmdlets per rule takes minutes for that many.
const rulesScript = `$fw = New-Object -ComObject HNetCfg.FwPolicy2
$result = @(foreach ($r in $fw.Rules) {
  @{ name = [string]$r.Name; description = [string]$r.Description; group = [string]$r.Grouping; enabled = [bool]$r.Enabled
    direction = [int]$r.Direction; action = [int]$r.Action; profiles = [int]$r.Profiles; protocol = [int]$r.Protocol
    localPorts = [string]$r.LocalPorts; remotePorts = [string]$r.RemotePorts; localAddresses = [string]$r.LocalAddresses
    remoteAddresses = [string]$r.RemoteAddresses; icmpTypesAndCodes = [string]$r.IcmpTypesAndCodes
    applicationName = [string]$r.ApplicationName; serviceName = [string]$r.serviceName
    interfaceTypes = [string]$r.InterfaceTypes; edgeTraversal = [bool]$r.EdgeTraversal }
})`

var procLoadIndirect = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHLoadIndirectString")

// resolve turns an indirect string such as @FirewallAPI.dll,-32752 into the text the firewall console shows;
// it returns s when that fails.
func resolve(s string) string {
	src, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return s
	}
	buf := make([]uint16, 1024)
	if hr, _, _ := procLoadIndirect.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0); hr != 0 {
		return s
	}
	return windows.UTF16ToString(buf)
}

type winSystem struct{}

func newSystem() system { return winSystem{} }

func (winSystem) Rules() ([]raw, error) {
	var rules []raw
	if err := winps.Run(winps.Script{Code: rulesScript}, nil, &rules); err != nil {
		return nil, err
	}
	// The COM object gives rule names as shown, but groups as written; a few hundred rules share a few groups.
	seen := map[string]string{}
	for i, r := range rules {
		if !strings.HasPrefix(r.Group, "@") {
			continue
		}
		g, ok := seen[r.Group]
		if !ok {
			g = resolve(r.Group)
			seen[r.Group] = g
		}
		if g != r.Group {
			rules[i].Group, rules[i].GroupSource = g, r.Group
		}
	}
	return rules, nil
}
