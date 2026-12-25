// SPDX-License-Identifier: Apache-2.0

package main

// diskScript lists every disk through the Storage module. It takes no parameters: the inputs select in
// Go, so a choice that matches nothing is an empty list and not a "not found" error. A disk is
// initialized when it has a partition style; RAW means it has none yet.
const diskScript = `$result = @{ disks = @(Get-Disk | Sort-Object Number | ForEach-Object {
  [ordered]@{
    number = [int]$_.Number; uniqueId = [string]$_.UniqueId; path = [string]$_.Path; friendlyName = [string]$_.FriendlyName
    busType = [string]$_.BusType; size = [uint64]$_.Size; allocatedSize = [uint64]$_.AllocatedSize
    partitionStyle = [string]$_.PartitionStyle; initialized = ([string]$_.PartitionStyle -ne 'RAW')
    numberOfPartitions = [int]$_.NumberOfPartitions; isOffline = [bool]$_.IsOffline
    offlineReason = if ($_.OfflineReason) { [string]$_.OfflineReason } else { $null }
    isReadOnly = [bool]$_.IsReadOnly; isBoot = [bool]$_.IsBoot; isSystem = [bool]$_.IsSystem
    healthStatus = [string]$_.HealthStatus; operationalStatus = [string](@($_.OperationalStatus) -join ', ')
  }
}) }`
