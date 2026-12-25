// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
)

// readScript lists the capabilities with the Dism module's Get-WindowsCapability, then reads each match by
// its exact name for the details, when there are at most $params.limit matches.
const readScript = `$p = @{ Online = $true }
if ($params.sources) { $p.Source = [string[]]@($params.sources) }
if ($params.limitAccess) { $p.LimitAccess = $true }
if ($params.logLevel) { $p.LogLevel = [string]$params.logLevel }
if ($params.logPath) { $p.LogPath = [string]$params.logPath }
$re = [string]$params.regex
$all = @(Get-WindowsCapability @p | Where-Object { [string]$_.Name -match $re })
$detailed = $all.Count -le [int]$params.limit
$list = @(foreach ($c in $all) {
  if ($detailed) { $c = Get-WindowsCapability @p -Name ([string]$c.Name) | Select-Object -First 1 }
  @{ name = [string]$c.Name; state = [string]$c.State; displayName = [string]$c.DisplayName; description = [string]$c.Description
    downloadSize = [long]$c.DownloadSize; installSize = [long]$c.InstallSize }
})
$result = @{ detailed = $detailed; capabilities = $list }`

type winSystem struct{}

func newSystem() system { return winSystem{} }

func (winSystem) Capabilities(q query) (l listing, err error) {
	// DISM refuses every read of the running Windows without administrator rights.
	if !windows.GetCurrentProcessToken().IsElevated() {
		return l, errors.New("DISM needs an agent running as administrator, also to read")
	}
	err = winps.Run(winps.Script{Code: readScript, Module: "Dism"}, q, &l)
	return l, err
}
