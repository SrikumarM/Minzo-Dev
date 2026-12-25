// SPDX-License-Identifier: Apache-2.0

package main

// volumeScript lists every volume through the Storage module. It takes no parameters: the inputs select
// in Go, so a choice that matches nothing is an empty list and not a "not found" error.
const volumeScript = `function MzLetter($c) { if ($null -ne $c -and [int][char]$c -ne 0) { [string]$c } else { $null } }
$result = @{ volumes = @(Get-Volume | Sort-Object DriveLetter, Path | ForEach-Object {
  [ordered]@{
    driveLetter = MzLetter $_.DriveLetter; path = [string]$_.Path; fileSystemLabel = [string]$_.FileSystemLabel
    fileSystem = [string]$_.FileSystem; fileSystemType = [string]$_.FileSystemType
    allocationUnitSize = if ($_.AllocationUnitSize) { [uint32]$_.AllocationUnitSize } else { $null }
    size = [uint64]$_.Size; sizeRemaining = [uint64]$_.SizeRemaining; driveType = [string]$_.DriveType
    healthStatus = [string]$_.HealthStatus; operationalStatus = @($_.OperationalStatus | ForEach-Object { [string]$_ })
    dedupMode = [string]$_.DedupMode
  }
}) }`
