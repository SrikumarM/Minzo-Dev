// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// The scripts are constants: user values reach them only as MZ_FW_* environment variables. Rules are
// matched with -eq over the local store, as -DisplayName would read * and [ in a name as wildcards.
// shortcut: listing every local rule takes a few seconds; filter in CIM first if that gets too slow.
const (
	byName = `$rules = @(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object { $_.DisplayName -eq $env:MZ_FW_NAME })
`
	byID = `$rules = @(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object { $_.Name -eq $env:MZ_FW_ID })
if ($rules.Count -ne 1) { throw "the rule $($env:MZ_FW_ID) is gone" }
`
	params = `$p = @{}
foreach ($x in ($env:MZ_FW_PARAMS | ConvertFrom-Json).psobject.Properties) { $p[$x.Name] = $x.Value }
`
	findScript = byName + `$r = $rules | ForEach-Object {
  $pf = $_ | Get-NetFirewallPortFilter
  $af = $_ | Get-NetFirewallApplicationFilter
  $adf = $_ | Get-NetFirewallAddressFilter
  $sf = $_ | Get-NetFirewallServiceFilter
  [pscustomobject]@{ ID = $_.Name; DisplayName = $_.DisplayName; Enabled = [string]$_.Enabled; Direction = [string]$_.Direction
    Action = [string]$_.Action; Profile = [string]$_.Profile; Description = [string]$_.Description; Protocol = [string]$pf.Protocol
    LocalPort = @($pf.LocalPort | ForEach-Object { [string]$_ }); RemotePort = @($pf.RemotePort | ForEach-Object { [string]$_ }); Program = [string]$af.Program
    Group = [string]$_.Group; DisplayGroup = [string]$_.DisplayGroup; Service = [string]$sf.Service
    LocalAddress = @($adf.LocalAddress | ForEach-Object { [string]$_ }); RemoteAddress = @($adf.RemoteAddress | ForEach-Object { [string]$_ })
    IcmpType = @($pf.IcmpType | ForEach-Object { [string]$_ }) }
}
ConvertTo-Json -InputObject @($r) -Compress -Depth 3`
	createScript = params + `New-NetFirewallRule @p | Out-Null`
	// Set-NetFirewallRule -Group picks rules by group, so the group is set on the rule's own object and saved from it.
	updateScript = params + byID + `$g = $null
if ($p.ContainsKey('Group')) { $g = [string]$p['Group']; $p.Remove('Group') }
if ($p.Count -gt 0) { $rules | Set-NetFirewallRule @p }
if ($null -ne $g) {
` + byID + `  $rules[0].Group = $g
  $rules[0] | Set-NetFirewallRule
}`
	removeScript = byName + `$rules | Remove-NetFirewallRule`
)

type winFirewall struct{}

func open() firewall { return winFirewall{} }

func (winFirewall) Find(name string) ([]rule, error) {
	out, err := powershell(findScript, "MZ_FW_NAME="+name)
	if err != nil {
		return nil, fmt.Errorf("read the firewall rules: %w", err)
	}
	var rules []rule
	if err := json.Unmarshal(out, &rules); err != nil {
		return nil, fmt.Errorf("read the firewall rules: %w", err)
	}
	return rules, nil
}

func (winFirewall) Create(p map[string]any) error { return change(createScript, p, "") }

func (winFirewall) Update(id string, p map[string]any) error { return change(updateScript, p, id) }

func (winFirewall) Remove(name string) error {
	if err := admin(); err != nil {
		return err
	}
	_, err := powershell(removeScript, "MZ_FW_NAME="+name)
	return err
}

func change(script string, p map[string]any, id string) error {
	if err := admin(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = powershell(script, "MZ_FW_PARAMS="+string(b), "MZ_FW_ID="+id)
	return err
}

func admin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing firewall rules needs an agent running as administrator")
	}
	return nil
}

// powershell runs script and returns its standard output. -EncodedCommand keeps the script's quotes intact,
// and the try/catch turns a failure into one plain line on standard error.
func powershell(script string, env ...string) ([]byte, error) {
	full := "[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false\n$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n" +
		// Warnings and information would otherwise reach standard output and spoil the JSON.
		"$WarningPreference = 'SilentlyContinue'\n$InformationPreference = 'SilentlyContinue'\n" +
		"try {\n" + script + "\n} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
	u := utf16.Encode([]rune(full))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("powershell.exe: %w", err)
	}
	return bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")), nil
}
