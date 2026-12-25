// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/protect"
)

// The Storage module's cmdlets are the documented way to read and change partitions; the Win32 way
// (IOCTL_DISK_SET_DRIVE_LAYOUT_EX) would mean writing partition tables by hand.

const listScript = `$result = @{
  disks = @(Get-Disk | ForEach-Object { $d = $_; @{ number = [int]$d.Number; uniqueId = [string]$d.UniqueId; style = [string]$d.PartitionStyle
    isSystem = [bool]$d.IsSystem; isBoot = [bool]$d.IsBoot; isOffline = [bool]$d.IsOffline; isReadOnly = [bool]$d.IsReadOnly } })
  partitions = @(Get-Partition -ErrorAction SilentlyContinue | ForEach-Object {
    $p = $_
    $l = [string]$p.DriveLetter
    if ($l -notmatch '^[A-Za-z]$') { $l = '' }
    $paths = @($p.AccessPaths | Where-Object { $_ } | ForEach-Object { [string]$_ })
    @{ diskNumber = [int]$p.DiskNumber; partitionNumber = [int]$p.PartitionNumber; driveLetter = $l; accessPaths = $paths
       offset = [uint64]$p.Offset; size = [uint64]$p.Size; gptType = [string]$p.GptType; mbrType = [int]$p.MbrType
       isActive = [bool]$p.IsActive; isHidden = [bool]$p.IsHidden; isReadOnly = [bool]$p.IsReadOnly; isOffline = [bool]$p.IsOffline
       isSystem = [bool]$p.IsSystem; isBoot = [bool]$p.IsBoot } })
}`

const sizeScript = `$s = Get-PartitionSupportedSize -DiskNumber $params.disk -PartitionNumber $params.number
$result = @{ min = [uint64]$s.SizeMin; max = [uint64]$s.SizeMax }`

// checkDisk re-reads the disk and refuses it when it is no longer the one the task read.
const checkDisk = `$ConfirmPreference = 'None'
$d = Get-Disk -Number $params.disk
if ([string]$d.UniqueId -ne $params.uniqueId) { throw ('disk ' + $params.disk + ' is no longer the disk this task checked; run the task again') }
`

const createScript = checkDisk + `$a = @{ DiskNumber = $d.Number; DriveLetter = [char]$params.letter }
if ([uint64]$params.size -gt 0) { $a.Size = [uint64]$params.size } else { $a.UseMaximumSize = $true }
if ($params.gptType) { $a.GptType = [string]$params.gptType }
if ($params.mbrType) { $a.MbrType = [string]$params.mbrType }
if ($params.active) { $a.IsActive = $true }
if ($params.hidden) { $a.IsHidden = $true }
$p = New-Partition @a
$result = @{ diskNumber = [int]$p.DiskNumber; partitionNumber = [int]$p.PartitionNumber; driveLetter = [string]$params.letter
  offset = [uint64]$p.Offset; size = [uint64]$p.Size }`

// changeScript also refuses to remove, shrink, hide, take offline or make read-only the system, boot,
// EFI, recovery or reserved partition, whatever the task decided.
const changeScript = checkDisk + `$p = Get-Partition -DiskNumber $params.disk -PartitionNumber $params.number
if ([uint64]$p.Offset -ne [uint64]$params.offset) { throw ('partition ' + $params.number + ' of disk ' + $params.disk + ' is no longer the partition this task checked; run the task again') }
$keep = $p.IsSystem -or $p.IsBoot -or @(39, 239) -contains [int]$p.MbrType -or @('{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}', '{de94bba4-06d1-4d40-a16a-bfd50179d6ac}', '{e3c9e316-0b5c-4db8-817d-f92df00215ae}') -contains [string]$p.GptType
$at = @{ DiskNumber = $d.Number; PartitionNumber = $p.PartitionNumber }
$v = $params.value
$harm = @('remove', 'letter') -contains $params.action
if ($params.action -eq 'resize' -and [uint64]$v -lt [uint64]$p.Size) { $harm = $true }
if (@('hidden', 'readOnly', 'offline') -contains $params.action -and $v) { $harm = $true }
if ($keep -and $harm) { throw ('partition ' + $params.number + ' of disk ' + $params.disk + ' is a system, boot, EFI, recovery or reserved partition; this task never changes it that way') }
switch ($params.action) {
  'remove' { Remove-Partition @at }
  'resize' { Resize-Partition @at -Size ([uint64]$v) }
  'letter' { Set-Partition @at -NewDriveLetter ([char][string]$v) }
  'active' { Set-Partition @at -IsActive ([bool]$v) }
  'hidden' { Set-Partition @at -IsHidden ([bool]$v) }
  'readOnly' { Set-Partition @at -IsReadOnly ([bool]$v) }
  'offline' { Set-Partition @at -IsOffline ([bool]$v) }
  default { throw ('unknown action ' + $params.action) }
}`

type winStorage struct{}

func open() storage { return winStorage{} }

func (winStorage) List() ([]disk, []partition, error) {
	var res struct {
		Disks      []disk      `json:"disks"`
		Partitions []partition `json:"partitions"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: listScript, Timeout: 5 * time.Minute}, nil, &res)
	return res.Disks, res.Partitions, err
}

// SupportedSize can take minutes on a big volume: Windows works out how far the file system can shrink.
func (winStorage) SupportedSize(p partition) (uint64, uint64, error) {
	var res struct{ Min, Max uint64 }
	err := winps.Run(winps.Script{Module: "Storage", Code: sizeScript, Timeout: 30 * time.Minute},
		map[string]any{"disk": p.DiskNumber, "number": p.PartitionNumber}, &res)
	return res.Min, res.Max, err
}

func (winStorage) Protected() (map[string]string, error) { return protect.Volumes() }

func (winStorage) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func (winStorage) Create(n newPartition) (partition, error) {
	var p partition
	err := winps.Run(winps.Script{Module: "Storage", Code: createScript, Timeout: 30 * time.Minute},
		map[string]any{"disk": n.Disk.Number, "uniqueId": n.Disk.UniqueID, "letter": n.Letter, "size": n.Size,
			"gptType": n.GptType, "mbrType": n.MbrType, "active": n.Active, "hidden": n.Hidden}, &p)
	return p, err
}

func (winStorage) Change(d disk, p partition, action string, value any) error {
	return winps.Run(winps.Script{Module: "Storage", Code: changeScript, Timeout: 2 * time.Hour},
		map[string]any{"disk": p.DiskNumber, "uniqueId": d.UniqueID, "number": p.PartitionNumber, "offset": p.Offset,
			"action": action, "value": value}, nil)
}
