// SPDX-License-Identifier: Apache-2.0

package main

// partitionScript lists every partition through the Storage module. It takes no parameters: the inputs
// select in Go, so a choice that matches nothing is an empty list and not a "not found" error.
const partitionScript = `function MzLetter($c) { if ($null -ne $c -and [int][char]$c -ne 0) { [string]$c } else { $null } }
$result = @{ partitions = @(Get-Partition | Sort-Object DiskNumber, PartitionNumber | ForEach-Object {
  [ordered]@{
    diskNumber = [int]$_.DiskNumber; partitionNumber = [int]$_.PartitionNumber; driveLetter = MzLetter $_.DriveLetter
    accessPaths = @($_.AccessPaths | Where-Object { $_ } | ForEach-Object { [string]$_ })
    offset = [uint64]$_.Offset; size = [uint64]$_.Size; type = [string]$_.Type
    gptType = if ($_.GptType) { [string]$_.GptType } else { $null }
    mbrType = if ($null -ne $_.MbrType) { [int]$_.MbrType } else { $null }
    guid = if ($_.Guid) { [string]$_.Guid } else { $null }
    isActive = [bool]$_.IsActive; isBoot = [bool]$_.IsBoot; isSystem = [bool]$_.IsSystem; isHidden = [bool]$_.IsHidden
    isReadOnly = [bool]$_.IsReadOnly; isOffline = [bool]$_.IsOffline; isShadowCopy = [bool]$_.IsShadowCopy
    noDefaultDriveLetter = [bool]$_.NoDefaultDriveLetter
    operationalStatus = [string](@($_.OperationalStatus) -join ', '); transitionState = [int]$_.TransitionState
  }
}) }`
