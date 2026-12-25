// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They use the
// IIS configuration API that Get-IISServerManager returns (module IISAdministration), not the IIS: drive of
// WebAdministration, whose paths read [ ] * ? in names as wildcards. Names are matched with -eq, which
// ignores case as IIS does. The stored password is only compared, never returned.
const (
	readScript = `$sm = Get-IISServerManager
$site = @($sm.Sites | Where-Object { $_.Name -eq $params.site }) | Select-Object -First 1
$r = @{ siteExists = ($null -ne $site); exists = $false; folderExists = $false; poolExists = $false; passwordSame = $false }
if ($params.physicalPath) {
  $r.folderExists = Test-Path -LiteralPath ([Environment]::ExpandEnvironmentVariables([string]$params.physicalPath)) -PathType Container
}
if ($params.applicationPool) {
  $r.poolExists = $null -ne (@($sm.ApplicationPools | Where-Object { $_.Name -eq $params.applicationPool }) | Select-Object -First 1)
}
if ($site) {
  $r.defaultPool = [string]$site.ApplicationDefaults.ApplicationPoolName
  $app = @($site.Applications | Where-Object { $_.Path -eq $params.path }) | Select-Object -First 1
  if ($app) {
    $r.exists = $true
    $r.applicationPool = [string]$app.ApplicationPoolName
    $vd = @($app.VirtualDirectories | Where-Object { $_.Path -eq '/' }) | Select-Object -First 1
    if ($vd) {
      $r.physicalPath = [string]$vd.PhysicalPath
      $r.expandedPath = [Environment]::ExpandEnvironmentVariables([string]$vd.PhysicalPath)
      $r.userName = [string]$vd.UserName
      if ($params.password) { $r.passwordSame = ([string]$vd.Password) -ceq ([string]$params.password) }
    }
  }
}
$result = [pscustomobject]$r`

	// applyScript makes one change, picked by $params.action, and commits it at once.
	applyScript = `$sm = Get-IISServerManager
$site = @($sm.Sites | Where-Object { $_.Name -eq $params.site }) | Select-Object -First 1
if (-not $site) { throw ('the site ' + $params.site + ' does not exist') }
$app = @($site.Applications | Where-Object { $_.Path -eq $params.path }) | Select-Object -First 1
switch ($params.action) {
  'remove' { if ($app) { $site.Applications.Remove($app) } }
  'add' {
    if ($app) { throw ('the web application ' + $params.path + ' exists already') }
    $app = $site.Applications.Add([string]$params.path, [string]$params.physicalPath)
  }
  'set' { if (-not $app) { throw ('the web application ' + $params.path + ' does not exist') } }
  default { throw ('unknown change ' + $params.action) }
}
if ($params.action -ne 'remove') {
  $vd = @($app.VirtualDirectories | Where-Object { $_.Path -eq '/' }) | Select-Object -First 1
  if (-not $vd) { throw ('the web application ' + $params.path + ' has no root virtual directory') }
  if ($params.physicalPath) { $vd.PhysicalPath = [string]$params.physicalPath }
  if ($params.applicationPool) { $app.ApplicationPoolName = [string]$params.applicationPool }
  if ($params.setCredentials) { $vd.UserName = [string]$params.userName; $vd.Password = [string]$params.password }
}
$sm.CommitChanges()`
)
