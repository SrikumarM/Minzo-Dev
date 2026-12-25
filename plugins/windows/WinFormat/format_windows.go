// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/protect"
)

// Format-Volume is the documented way to format with every option here (ReFS integrity streams, large
// file records); the Win32 way is the undocumented FormatEx export of fmifs.dll.

const listScript = `$result = @{ volumes = @(Get-Volume | ForEach-Object {
  $v = $_
  $l = [string]$v.DriveLetter
  if ($l -notmatch '^[A-Za-z]$') { $l = '' }
  $p = $v | Get-Partition -ErrorAction SilentlyContinue | Select-Object -First 1
  @{ path = [string]$v.Path; driveLetter = $l; label = [string]$v.FileSystemLabel; fileSystem = [string]$v.FileSystem
     size = [uint64]$v.Size; allocationUnitSize = [uint64]$v.AllocationUnitSize; driveType = [string]$v.DriveType
     hasPartition = [bool]$p; diskNumber = [int]$p.DiskNumber; partitionNumber = [int]$p.PartitionNumber
     isSystem = [bool]$p.IsSystem; isBoot = [bool]$p.IsBoot }
}) }`

// checkVolume re-reads the volume and refuses it when it is gone, is the system or boot partition, or its
// file system changed since the task read it.
const checkVolume = `$ConfirmPreference = 'None'
$v = Get-Volume -Path $params.path
if (-not $v -or [string]$v.Path -ne $params.path) { throw ('the volume ' + $params.path + ' is no longer there; run the task again') }
$p = $v | Get-Partition -ErrorAction SilentlyContinue | Select-Object -First 1
if ($p -and ($p.IsSystem -or $p.IsBoot)) { throw ('the volume ' + $params.path + ' is the system or boot volume; this task never changes it') }
if ([string]$v.FileSystem -ne [string]$params.fileSystemNow) { throw ('the file system of the volume ' + $params.path + ' changed since the task read it; run the task again') }
`

// formatScript also refuses a volume that shows no file system because BitLocker keeps it locked, and one
// whose BitLocker state cannot be read: a locked volume looks RAW.
const formatScript = checkVolume + `if (-not $v.FileSystem -and (Get-Command Get-BitLockerVolume -ErrorAction SilentlyContinue)) {
  $mp = $params.path
  if ([string]$v.DriveLetter -match '^[A-Za-z]$') { $mp = [string]$v.DriveLetter + ':' }
  try { $b = Get-BitLockerVolume -MountPoint $mp } catch { throw ('the volume ' + $params.path + ' shows no file system, and checking whether BitLocker keeps it locked failed, so it is not formatted: ' + $_.Exception.Message) }
  if ($b -and [string]$b.VolumeStatus -ne 'FullyDecrypted') { throw ('the volume ' + $params.path + ' is encrypted with BitLocker and may be locked; unlock it or turn BitLocker off first') }
}
$a = @{ FileSystem = [string]$params.fileSystem; Full = [bool]$params.full; Force = [bool]$params.force }
if ($params.label) { $a.NewFileSystemLabel = [string]$params.label }
if ($params.allocationUnitSize) { $a.AllocationUnitSize = [uint32]$params.allocationUnitSize }
if ($null -ne $params.largeFrs) { $a.UseLargeFRS = [bool]$params.largeFrs }
if ($null -ne $params.compress) { $a.Compress = [bool]$params.compress }
if ($null -ne $params.integrityStreams) { $a.SetIntegrityStreams = [bool]$params.integrityStreams }
$null = $v | Format-Volume @a`

const labelScript = checkVolume + `$null = $v | Set-Volume -NewFileSystemLabel ([string]$params.label)`

type winStorage struct{}

func open() storage { return winStorage{} }

func (winStorage) Volumes() ([]volume, error) {
	var res struct {
		Volumes []volume `json:"volumes"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: listScript, Timeout: 5 * time.Minute}, nil, &res)
	return res.Volumes, err
}

func (winStorage) Protected() (map[string]string, error) { return protect.Volumes() }

func (winStorage) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// Format gives an optional boolean to the script only when its input was set, so an empty one keeps
// Format-Volume's default.
func (winStorage) Format(v volume, f formatting) error {
	// A volume BitLocker keeps locked looks RAW, and Get-BitLockerVolume is missing where the feature is
	// not installed, so its header is read too; a volume that cannot be read is not formatted.
	if v.FileSystem == "" || strings.EqualFold(v.FileSystem, "RAW") {
		if err := notLocked(v.Path); err != nil {
			return err
		}
	}
	p := map[string]any{"path": v.Path, "fileSystemNow": v.FileSystem, "fileSystem": f.FileSystem, "label": f.Label,
		"allocationUnitSize": f.AllocationUnitSize, "full": f.Full, "force": f.Force}
	for k, fl := range map[string]flag{"largeFrs": f.LargeFrs, "compress": f.Compress, "integrityStreams": f.IntegrityStreams} {
		if fl.set {
			p[k] = fl.value
		}
	}
	// A full format writes every sector, which takes hours on a big disk.
	return winps.Run(winps.Script{Module: "Storage", Code: formatScript, Timeout: 24 * time.Hour}, p, nil)
}

// notLocked reads the first sector of the volume at path, \\?\Volume{...}\, and fails when it is a
// BitLocker header or cannot be read.
func notLocked(path string) error {
	fail := func(why string, err error) error {
		return fmt.Errorf("the volume %s shows no file system, and %s, so it is not formatted: %w", path, why, err)
	}
	dev, err := windows.UTF16PtrFromString(strings.TrimSuffix(path, `\`))
	if err != nil {
		return fail("its path is not valid", err)
	}
	h, err := windows.CreateFile(dev, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return fail("opening it to check for BitLocker failed", err)
	}
	defer windows.CloseHandle(h)
	// 4096 bytes is whole sectors of 512 or 4096 bytes, as a volume read must be.
	buf := make([]byte, 4096)
	var n uint32
	if err := windows.ReadFile(h, buf, &n, nil); err != nil {
		return fail("reading its first sector to check for BitLocker failed", err)
	}
	if n < 512 {
		return fmt.Errorf("the volume %s shows no file system, and its first sector could not be read whole to check for BitLocker, so it is not formatted", path)
	}
	if bitLocked(buf[:n]) {
		return fmt.Errorf("the volume %s is encrypted with BitLocker and locked; unlock it or turn BitLocker off first", path)
	}
	return nil
}

func (winStorage) SetLabel(v volume, label string) error {
	return winps.Run(winps.Script{Module: "Storage", Code: labelScript, Timeout: 5 * time.Minute},
		map[string]any{"path": v.Path, "fileSystemNow": v.FileSystem, "label": label}, nil)
}
