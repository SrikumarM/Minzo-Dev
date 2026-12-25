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

// The scripts are constants: user values reach them only as MZ_FEATURE_* environment variables.
const (
	serverRead = `$r = Get-WindowsFeature | ForEach-Object { [pscustomobject]@{ Name = $_.Name; Installed = [bool]$_.Installed; Sub = @($_.SubFeatures | Where-Object { $_ }) } }
ConvertTo-Json -InputObject @($r) -Compress -Depth 3`
	clientRead = `$r = Get-CimInstance Win32_OptionalFeature | ForEach-Object { [pscustomobject]@{ Name = $_.Name; Installed = ($_.InstallState -eq 1); Sub = @() } }
ConvertTo-Json -InputObject @($r) -Compress -Depth 3`
	params = `$p = @{}
$names = @($env:MZ_FEATURE_NAMES -split "` + "`n" + `")
function Get-Restart($r) { if (@($r | Where-Object { [string]$_.RestartNeeded -ne 'No' -and [string]$_.RestartNeeded -ne 'False' }).Count) { 'yes' } else { 'no' } }
`
	serverInstall = params + `$p.Name = $names
if ($env:MZ_FEATURE_SUB -eq '1') { $p.IncludeAllSubFeature = $true }
if ($env:MZ_FEATURE_TOOLS -eq '1') { $p.IncludeManagementTools = $true }
if ($env:MZ_FEATURE_SOURCE) { $p.Source = $env:MZ_FEATURE_SOURCE }
$r = Install-WindowsFeature @p
if (-not $r.Success) { throw "Install-WindowsFeature did not succeed, exit code $([string]$r.ExitCode)" }
Get-Restart $r`
	serverRemove = params + `$p.Name = $names
if ($env:MZ_FEATURE_TOOLS -eq '1') { $p.IncludeManagementTools = $true }
$r = Uninstall-WindowsFeature @p
if (-not $r.Success) { throw "Uninstall-WindowsFeature did not succeed, exit code $([string]$r.ExitCode)" }
Get-Restart $r`
	clientEnable = params + `$p.Online = $true; $p.NoRestart = $true; $p.FeatureName = $names
if ($env:MZ_FEATURE_SUB -eq '1') { $p.All = $true }
if ($env:MZ_FEATURE_SOURCE) { $p.Source = $env:MZ_FEATURE_SOURCE; $p.LimitAccess = $true }
Get-Restart (Enable-WindowsOptionalFeature @p)`
	clientDisable = params + `$p.Online = $true; $p.NoRestart = $true; $p.FeatureName = $names
Get-Restart (Disable-WindowsOptionalFeature @p)`
)

type winFeatures struct{ server bool }

func open() (features, error) {
	// ProductType 1 is a workstation; 2 (domain controller) and 3 are Windows Server.
	return winFeatures{server: windows.RtlGetVersion().ProductType != 1}, nil
}

func (w winFeatures) Server() bool { return w.server }

func (w winFeatures) Read() ([]feature, error) {
	script := clientRead
	if w.server {
		script = serverRead
	}
	out, err := powershell(script)
	if err != nil {
		return nil, fmt.Errorf("read the features: %w", err)
	}
	var list []feature
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("read the features: %w", err)
	}
	return list, nil
}

func (w winFeatures) Install(names []string, o options) (bool, error) {
	script := clientEnable
	if w.server {
		script = serverInstall
	}
	return w.change(script, names, o)
}

func (w winFeatures) Remove(names []string, o options) (bool, error) {
	script := clientDisable
	if w.server {
		script = serverRemove
	}
	return w.change(script, names, o)
}

func (winFeatures) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing Windows features needs an agent running as administrator")
	}
	return nil
}

func (w winFeatures) change(script string, names []string, o options) (bool, error) {
	flag := map[bool]string{true: "1", false: "0"}
	out, err := powershell(script, "MZ_FEATURE_NAMES="+strings.Join(names, "\n"), "MZ_FEATURE_SUB="+flag[o.subFeatures],
		"MZ_FEATURE_TOOLS="+flag[o.managementTools], "MZ_FEATURE_SOURCE="+o.source)
	if err != nil {
		return false, err
	}
	lines := strings.Fields(string(out))
	return len(lines) > 0 && lines[len(lines)-1] == "yes", nil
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
