// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "minzo.dev/plugins/internal/winps"

// readScript uses the Task Scheduler COM objects, which take names exactly (as WinScheduledTask's getScript
// does), and lists hidden tasks too. A missing folder or task reads as missing; any other error, such as
// access denied, fails the step. props copies the plain properties of a COM object, dates as ISO 8601.
const readScript = `$s = New-Object -ComObject Schedule.Service
$s.Connect()
$props = { param($o) $h = @{}
  if ($null -eq $o) { return $h }
  foreach ($q in $o.PSObject.Properties) {
    try { $v = $q.Value } catch { continue }
    if ($q.Name -eq 'XmlText' -or $q.Name -eq 'Xml') { continue }
    if ($v -is [DateTime]) { $h[$q.Name] = $v.ToString('o') }
    elseif ($null -eq $v -or $v -is [string] -or $v -is [ValueType]) { $h[$q.Name] = $v }
  }
  $h }
$r = @{ folderExists = $false; taskNames = @(); task = $null }
$f = $null
try { $f = $s.GetFolder([string]$params.folder) } catch [System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException] { }
if ($f) {
  $r.folderExists = $true
  $r.taskNames = @($f.GetTasks(1) | ForEach-Object { [string]$_.Name })
  if ($params.name) {
    $t = $null
    try { $t = $f.GetTask([string]$params.name) } catch [System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException] { }
    if ($t) {
      $d = $t.Definition
      $set = & $props $d.Settings
      $set.IdleSettings = & $props $d.Settings.IdleSettings
      $set.NetworkSettings = & $props $d.Settings.NetworkSettings
      $set.MaintenanceSettings = & $props $d.Settings.MaintenanceSettings
      $r.task = @{ actions = @(foreach ($a in $d.Actions) { & $props $a })
        triggers = @(foreach ($g in $d.Triggers) { $h = & $props $g; $h.Repetition = & $props $g.Repetition; $h })
        principal = & $props $d.Principal; registrationInfo = & $props $d.RegistrationInfo; settings = $set; state = & $props $t }
    }
  }
}
$result = $r`

type winSystem struct{}

func newSystem() system { return winSystem{} }

func (winSystem) Read(folder, name string) (f folder, err error) {
	err = winps.Run(winps.Script{Code: readScript}, map[string]string{"folder": folder, "name": name}, &f)
	return f, err
}
