// SPDX-License-Identifier: Apache-2.0

package main

// diskScript lists every disk through the Storage module, with the details its parameters ask for. A
// choice of disk is made in Go, so a disk that does not exist is an empty list and not a "not found"
// error. Volumes go under the partitions whose access paths hold the volume's path; physical disks are
// the storage-space disk's backing devices, or the one with the disk's number as its DeviceId.
const diskScript = `function MzLetter($c) { if ($null -ne $c -and [int][char]$c -ne 0) { [string]$c } else { $null } }
function MzStatus($s) { @($s | ForEach-Object { [string]$_ }) -join ', ' }
function MzPhysical($p) {
  [ordered]@{
    deviceId = [string]$p.DeviceId; friendlyName = [string]$p.FriendlyName; model = [string]$p.Model
    manufacturer = [string]$p.Manufacturer; serialNumber = ([string]$p.SerialNumber).Trim(); uniqueId = [string]$p.UniqueId
    firmwareVersion = [string]$p.FirmwareVersion; mediaType = [string]$p.MediaType; busType = [string]$p.BusType
    size = [uint64]$p.Size; allocatedSize = [uint64]$p.AllocatedSize; logicalSectorSize = [uint64]$p.LogicalSectorSize
    physicalSectorSize = [uint64]$p.PhysicalSectorSize; spindleSpeed = [uint64]$p.SpindleSpeed; usage = [string]$p.Usage
    canPool = [bool]$p.CanPool; cannotPoolReason = MzStatus $p.CannotPoolReason; isPartial = [bool]$p.IsPartial
    physicalLocation = [string]$p.PhysicalLocation; healthStatus = [string]$p.HealthStatus; operationalStatus = MzStatus $p.OperationalStatus
  }
}
$volumes = @{}
if ($params.volumes) {
  Get-Volume | ForEach-Object {
    $volumes[[string]$_.Path] = [ordered]@{
      driveLetter = MzLetter $_.DriveLetter; path = [string]$_.Path; fileSystemLabel = [string]$_.FileSystemLabel
      fileSystem = [string]$_.FileSystem; fileSystemType = [string]$_.FileSystemType
      allocationUnitSize = if ($_.AllocationUnitSize) { [uint32]$_.AllocationUnitSize } else { $null }
      size = [uint64]$_.Size; sizeRemaining = [uint64]$_.SizeRemaining; driveType = [string]$_.DriveType
      healthStatus = [string]$_.HealthStatus; operationalStatus = MzStatus $_.OperationalStatus; dedupMode = [string]$_.DedupMode
    }
  }
}
$partitions = @{}
if ($params.partitions -or $params.volumes) {
  Get-Partition | Sort-Object PartitionNumber | ForEach-Object {
    $p = [ordered]@{
      partitionNumber = [int]$_.PartitionNumber; driveLetter = MzLetter $_.DriveLetter
      accessPaths = @($_.AccessPaths | Where-Object { $_ } | ForEach-Object { [string]$_ })
      offset = [uint64]$_.Offset; size = [uint64]$_.Size; type = [string]$_.Type
      gptType = if ($_.GptType) { [string]$_.GptType } else { $null }
      mbrType = if ($null -ne $_.MbrType) { [int]$_.MbrType } else { $null }
      guid = if ($_.Guid) { [string]$_.Guid } else { $null }
      isActive = [bool]$_.IsActive; isBoot = [bool]$_.IsBoot; isSystem = [bool]$_.IsSystem; isHidden = [bool]$_.IsHidden
      isReadOnly = [bool]$_.IsReadOnly; isOffline = [bool]$_.IsOffline; isShadowCopy = [bool]$_.IsShadowCopy
      noDefaultDriveLetter = [bool]$_.NoDefaultDriveLetter; operationalStatus = MzStatus $_.OperationalStatus
      transitionState = [int]$_.TransitionState
    }
    if ($params.volumes) { $p.volumes = @($p.accessPaths | Where-Object { $volumes.ContainsKey($_) } | ForEach-Object { $volumes[$_] }) }
    $n = [int]$_.DiskNumber
    if (-not $partitions.ContainsKey($n)) { $partitions[$n] = New-Object System.Collections.ArrayList }
    [void]$partitions[$n].Add($p)
  }
}
$physical = @()
if ($params.physicalDisk) { $physical = @(Get-PhysicalDisk) }
$drives = @{}
if ($params.win32DiskDrive) {
  Get-CimInstance -ClassName Win32_DiskDrive | ForEach-Object {
    $drives[[int]$_.Index] = [ordered]@{
      index = [int]$_.Index; deviceId = [string]$_.DeviceID; caption = [string]$_.Caption; model = [string]$_.Model
      manufacturer = [string]$_.Manufacturer; serialNumber = ([string]$_.SerialNumber).Trim(); firmwareRevision = [string]$_.FirmwareRevision
      interfaceType = [string]$_.InterfaceType; mediaType = [string]$_.MediaType; pnpDeviceId = [string]$_.PNPDeviceID
      size = [uint64]$_.Size; partitions = [int]$_.Partitions; bytesPerSector = [int]$_.BytesPerSector
      sectorsPerTrack = [int]$_.SectorsPerTrack; totalCylinders = [uint64]$_.TotalCylinders; totalHeads = [int]$_.TotalHeads
      totalSectors = [uint64]$_.TotalSectors; totalTracks = [uint64]$_.TotalTracks; tracksPerCylinder = [int]$_.TracksPerCylinder
      signature = if ($_.Signature) { [uint32]$_.Signature } else { $null }; status = [string]$_.Status
      scsiBus = [int]$_.SCSIBus; scsiPort = [int]$_.SCSIPort; scsiTargetId = [int]$_.SCSITargetId; scsiLogicalUnit = [int]$_.SCSILogicalUnit
    }
  }
}
$result = @{ disks = @(Get-Disk | Sort-Object Number | ForEach-Object {
  $d = $_
  $o = [ordered]@{
    number = [int]$d.Number; friendlyName = [string]$d.FriendlyName; model = [string]$d.Model; manufacturer = [string]$d.Manufacturer
    serialNumber = ([string]$d.SerialNumber).Trim(); firmwareVersion = [string]$d.FirmwareVersion; uniqueId = [string]$d.UniqueId
    guid = if ($d.Guid) { [string]$d.Guid } else { $null }; path = [string]$d.Path; location = [string]$d.Location
    busType = [string]$d.BusType; size = [uint64]$d.Size; allocatedSize = [uint64]$d.AllocatedSize
    logicalSectorSize = [uint64]$d.LogicalSectorSize; physicalSectorSize = [uint64]$d.PhysicalSectorSize
    partitionStyle = [string]$d.PartitionStyle; partitionCount = [int]$d.NumberOfPartitions
    operationalStatus = MzStatus $d.OperationalStatus; healthStatus = [string]$d.HealthStatus; isOffline = [bool]$d.IsOffline
    isReadOnly = [bool]$d.IsReadOnly; isBoot = [bool]$d.IsBoot; isSystem = [bool]$d.IsSystem; isClustered = [bool]$d.IsClustered
  }
  if ($params.partitions -or $params.volumes) {
    $o.partitions = @()
    if ($partitions.ContainsKey([int]$d.Number)) { $o.partitions = @($partitions[[int]$d.Number]) }
  }
  # shortcut: a disk that is not a storage-space disk has no virtual disk and these cmdlets then write errors, so they are silenced; upgrade if a real read error must show
  $virtual = @()
  if ($params.virtualDisk -or $params.physicalDisk) { $virtual = @(Get-VirtualDisk -Disk $d -ErrorAction SilentlyContinue) }
  if ($params.virtualDisk) {
    $o.virtualDisk = $null
    if ($virtual.Count -gt 0) {
      $v = $virtual[0]
      $o.virtualDisk = [ordered]@{
        friendlyName = [string]$v.FriendlyName; uniqueId = [string]$v.UniqueId; size = [uint64]$v.Size
        allocatedSize = [uint64]$v.AllocatedSize; footprintOnPool = [uint64]$v.FootprintOnPool
        resiliencySettingName = [string]$v.ResiliencySettingName; provisioningType = [string]$v.ProvisioningType
        numberOfDataCopies = [int]$v.NumberOfDataCopies; numberOfColumns = [int]$v.NumberOfColumns
        physicalDiskRedundancy = [int]$v.PhysicalDiskRedundancy; interleave = [uint64]$v.Interleave
        isDeduplicationEnabled = [bool]$v.IsDeduplicationEnabled; isEnclosureAware = [bool]$v.IsEnclosureAware
        isManualAttach = [bool]$v.IsManualAttach; isSnapshot = [bool]$v.IsSnapshot; isTiered = [bool]$v.IsTiered
        healthStatus = [string]$v.HealthStatus; operationalStatus = MzStatus $v.OperationalStatus
      }
    }
  }
  if ($params.physicalDisk) {
    if ($virtual.Count -gt 0) { $backing = @(Get-PhysicalDisk -VirtualDisk $virtual[0] -ErrorAction SilentlyContinue) }
    else { $backing = @($physical | Where-Object { [string]$_.DeviceId -eq [string]$d.Number }) }
    $o.physicalDisks = @($backing | ForEach-Object { MzPhysical $_ })
    $o.physicalDisk = $null
    if ($o.physicalDisks.Count -eq 1) { $o.physicalDisk = $o.physicalDisks[0] }
  }
  if ($params.win32DiskDrive) { $o.win32DiskDrive = $drives[[int]$d.Number] }
  $o
}) }`
