// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/protect"
)

// The Storage module's cmdlets are the documented way to read and change disks; the Win32 way
// (IOCTL_DISK_CREATE_DISK and friends) would mean writing partition tables by hand.

const readScript = `$result = @{ disks = @(Get-Disk | ForEach-Object {
  $d = $_
  $paths = @(Get-Partition -DiskNumber $d.Number -ErrorAction SilentlyContinue | ForEach-Object { $_.AccessPaths } | Where-Object { $_ } | ForEach-Object { [string]$_ })
  @{ number = [int]$d.Number; uniqueId = [string]$d.UniqueId; path = [string]$d.Path; style = [string]$d.PartitionStyle
     name = [string]$d.FriendlyName; size = [uint64]$d.Size; isSystem = [bool]$d.IsSystem; isBoot = [bool]$d.IsBoot
     isOffline = [bool]$d.IsOffline; isReadOnly = [bool]$d.IsReadOnly; accessPaths = $paths }
}) }`

// changeScript re-reads the disk and refuses it when it is no longer the one checked, or is the system
// or boot disk, before it changes anything.
const changeScript = `$ConfirmPreference = 'None'
$d = Get-Disk -Number $params.number
if ([string]$d.UniqueId -ne $params.uniqueId -or [string]$d.Path -ne $params.path) { throw ('disk ' + $params.number + ' is no longer the disk this task checked; run the task again') }
if ($d.IsSystem -or $d.IsBoot) { throw ('disk ' + $params.number + ' is the system or boot disk; this task never changes it') }
switch ($params.action) {
  'online' { Set-Disk -Number $d.Number -IsOffline $false }
  'offline' { Set-Disk -Number $d.Number -IsOffline $true }
  'writable' { Set-Disk -Number $d.Number -IsReadOnly $false }
  'clear' { Clear-Disk -Number $d.Number -RemoveData -RemoveOEM }
  'initialize' { Initialize-Disk -Number $d.Number -PartitionStyle $params.style }
  default { throw ('unknown action ' + $params.action) }
}`

type winStorage struct{}

func open() storage { return winStorage{} }

func (winStorage) Disks() ([]disk, error) {
	var res struct {
		Disks []disk `json:"disks"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: readScript, Timeout: 5 * time.Minute}, nil, &res)
	return res.Disks, err
}

func (winStorage) Protected() (map[string]string, error) { return protect.Volumes() }

func (winStorage) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func (winStorage) Change(d disk, action, style string) error {
	return winps.Run(winps.Script{Module: "Storage", Code: changeScript, Timeout: 30 * time.Minute},
		map[string]any{"number": d.Number, "uniqueId": d.UniqueID, "path": d.Path, "action": action, "style": style}, nil)
}
