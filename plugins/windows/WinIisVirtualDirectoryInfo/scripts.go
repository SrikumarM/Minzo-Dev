// SPDX-License-Identifier: Apache-2.0

package main

// listScript is a constant and takes no parameters; the task filters the list. It uses the IIS
// configuration API that Get-IISServerManager returns (module IISAdministration). Each application's root
// directory (/) is the application itself, so it is left out. The list sits in a property, so PowerShell
// 5.1 keeps a one-item list a JSON array.
const listScript = `$sm = Get-IISServerManager
$list = @(foreach ($s in $sm.Sites) {
  foreach ($a in $s.Applications) {
    foreach ($v in $a.VirtualDirectories) {
      if ($v.Path -eq '/') { continue }
      [pscustomobject]@{ site = [string]$s.Name; application = [string]$a.Path; name = [string]$v.Path
        physicalPath = [string]$v.PhysicalPath; username = [string]$v.UserName }
    }
  }
})
$result = @{ items = $list }`
