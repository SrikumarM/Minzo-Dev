// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
)

// The scripts take no parameters; the name filter runs in Go.
const (
	serverRead = `$result = @(Get-WindowsFeature | ForEach-Object {
  $a = @{}
  if ($_.AdditionalInfo) { foreach ($k in $_.AdditionalInfo.Keys) { $a[[string]$k] = $_.AdditionalInfo[$k] } }
  @{ name = [string]$_.Name; displayName = [string]$_.DisplayName; description = [string]$_.Description
    installed = [bool]$_.Installed; installState = [string]$_.InstallState; featureType = [string]$_.FeatureType
    path = [string]$_.Path; depth = [int]$_.Depth; parent = [string]$_.Parent
    dependsOn = @($_.DependsOn | Where-Object { $_ } | ForEach-Object { [string]$_ })
    subFeatures = @($_.SubFeatures | Where-Object { $_ } | ForEach-Object { [string]$_ })
    systemService = @($_.SystemService | Where-Object { $_ } | ForEach-Object { [string]$_ })
    serverComponentDescriptor = [string]$_.ServerComponentDescriptor; bestPracticesModelId = [string]$_.BestPracticesModelId
    eventQuery = [string]$_.EventQuery; postConfigurationNeeded = [bool]$_.PostConfigurationNeeded; additionalInfo = $a }
})`
	clientRead = `$result = @(Get-CimInstance -ClassName Win32_OptionalFeature | ForEach-Object {
  @{ name = [string]$_.Name; caption = [string]$_.Caption; installState = [int]$_.InstallState }
})`
)

type winSystem struct{}

func newSystem() system { return winSystem{} }

// Server: ProductType 1 is a workstation; 2 (domain controller) and 3 are Windows Server (as WinFeature checks).
func (winSystem) Server() bool { return windows.RtlGetVersion().ProductType != 1 }

func (winSystem) ServerFeatures() ([]feature, error) {
	var out []feature
	err := winps.Run(winps.Script{Code: serverRead, Module: "ServerManager"}, nil, &out)
	return out, err
}

func (winSystem) OptionalFeatures() ([]optional, error) {
	var out []optional
	err := winps.Run(winps.Script{Code: clientRead}, nil, &out)
	return out, err
}
