// SPDX-License-Identifier: Apache-2.0

package main

// listScript is a constant and takes no parameters; the task filters the list. It uses the IIS
// configuration API that Get-IISServerManager returns (module IISAdministration). An application that
// names no pool runs in its site's default pool, so that one is reported. The list sits in a property, so
// PowerShell 5.1 keeps a one-item list a JSON array.
const listScript = `$sm = Get-IISServerManager
$list = @(foreach ($s in $sm.Sites) {
  foreach ($a in $s.Applications) {
    if ($a.Path -eq '/') { continue }
    $vd = @($a.VirtualDirectories | Where-Object { $_.Path -eq '/' }) | Select-Object -First 1
    $pool = [string]$a.ApplicationPoolName
    if (-not $pool) { $pool = [string]$s.ApplicationDefaults.ApplicationPoolName }
    [pscustomobject]@{ site = [string]$s.Name; path = [string]$a.Path; applicationPool = $pool
      physicalPath = [string]$vd.PhysicalPath; enabledProtocols = [string]$a.EnabledProtocols; username = [string]$vd.UserName }
  }
})
$result = @{ items = $list }`
