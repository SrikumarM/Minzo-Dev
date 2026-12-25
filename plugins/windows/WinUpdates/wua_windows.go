// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
)

// searcher opens a Windows Update Agent session and searches the chosen server for every update that
// is not installed. $params.server is one of the serverSelection choices, checked in Go first.
const searcher = `$s = New-Object -ComObject Microsoft.Update.Session
$s.ClientApplicationID = 'Minzo Dev'
$q = $s.CreateUpdateSearcher()
switch ([string]$params.server) {
  'managedServer' { $q.ServerSelection = 1 }
  'windowsUpdate' { $q.ServerSelection = 2 }
  'microsoftUpdate' { $q.ServerSelection = 3; $q.ServiceID = '7971f918-a847-4430-9279-4a52d1efe18d' }
  default { $q.ServerSelection = 0 }
}
$found = $q.Search('IsInstalled=0').Updates
`

// searchScript returns plain values for each update; the filtering is done in Go.
const searchScript = searcher + `$list = @(foreach ($u in $found) {
  @{
    id = [string]$u.Identity.UpdateID
    title = [string]$u.Title
    kb = @(foreach ($k in $u.KBArticleIDs) { [string]$k })
    categories = @(foreach ($c in $u.Categories) { @{ name = [string]$c.Name; id = [string]$c.CategoryID } })
    hidden = [bool]$u.IsHidden
    browseOnly = [bool]$u.BrowseOnly
    downloaded = [bool]$u.IsDownloaded
  }
})
$result = @{ rebootRequired = [bool](New-Object -ComObject Microsoft.Update.SystemInfo).RebootRequired; updates = $list }`

// applyScript searches again, takes the updates whose ids are in $params.ids, accepts their licence terms,
// downloads the ones not downloaded and, when $params.install is true, installs them. It never restarts.
const applyScript = searcher + `$want = @{}
foreach ($i in @($params.ids)) { $want[[string]$i] = $true }
$sel = New-Object -ComObject Microsoft.Update.UpdateColl
$dl = New-Object -ComObject Microsoft.Update.UpdateColl
foreach ($u in $found) {
  if (-not $want.ContainsKey([string]$u.Identity.UpdateID)) { continue }
  if (-not $u.EulaAccepted) { $u.AcceptEula() }
  [void]$sel.Add($u)
  if (-not $u.IsDownloaded) { [void]$dl.Add($u) }
}
$codes = @{}
if ($dl.Count -gt 0) {
  $d = $s.CreateUpdateDownloader()
  $d.Updates = $dl
  $r = $d.Download()
  for ($i = 0; $i -lt $dl.Count; $i++) { $codes[[string]$dl.Item($i).Identity.UpdateID] = [long]$r.GetUpdateResult($i).HResult }
}
$inst = @{}
$reboot = $false
if ($params.install) {
  $ic = New-Object -ComObject Microsoft.Update.UpdateColl
  foreach ($u in $sel) { if ($u.IsDownloaded) { [void]$ic.Add($u) } }
  if ($ic.Count -gt 0) {
    $in = $s.CreateUpdateInstaller()
    try { $in.ForceQuiet = $true } catch { }
    $in.Updates = $ic
    $r = $in.Install()
    $reboot = [bool]$r.RebootRequired
    for ($i = 0; $i -lt $ic.Count; $i++) {
      $x = $r.GetUpdateResult($i)
      $id = [string]$ic.Item($i).Identity.UpdateID
      $inst[$id] = ($x.ResultCode -eq 2 -or $x.ResultCode -eq 3)
      if (-not $inst[$id]) { $codes[$id] = [long]$x.HResult }
    }
  }
}
$out = @(foreach ($u in $sel) {
  $id = [string]$u.Identity.UpdateID
  @{ id = $id; downloaded = [bool]$u.IsDownloaded; installed = [bool]$inst[$id]; hresult = [long]$codes[$id] }
})
$result = @{ rebootRequired = ($reboot -or [bool](New-Object -ComObject Microsoft.Update.SystemInfo).RebootRequired); updates = $out }`

type wua struct{}

func open() agent { return wua{} }

func (wua) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func (wua) Search(server string) (found, error) {
	var f found
	// A search of the online service can take many minutes on a machine that is far behind.
	err := winps.Run(winps.Script{Code: searchScript, Timeout: 2 * time.Hour}, map[string]any{"server": server}, &f)
	return f, err
}

func (wua) Apply(server string, ids []string, install bool) (applied, error) {
	var a applied
	// Installing a large set of updates can take hours; the job's own timeout still applies.
	err := winps.Run(winps.Script{Code: applyScript, Timeout: 12 * time.Hour}, map[string]any{"server": server, "ids": ids, "install": install}, &a)
	return a, err
}
