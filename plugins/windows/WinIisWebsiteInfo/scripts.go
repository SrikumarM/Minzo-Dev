// SPDX-License-Identifier: Apache-2.0

package main

// sitesScript lists the sites through IISAdministration's Get-IISServerManager, matching the name exactly.
const sitesScript = `$sm = Get-IISServerManager
$want = [string]$params.name
$list = @()
foreach ($s in @($sm.Sites | Sort-Object -Property Name)) {
  if ($want -and $s.Name -ne $want) { continue }
  $r = [ordered]@{ name = [string]$s.Name; id = [int64]$s.Id; state = 'Unknown'; physicalPath = ''; applicationPool = ''
    preloadEnabled = $false; serverAutoStart = [bool]$s.ServerAutoStart; bindings = @() }
  try { $r.state = [string]$s.State } catch { }
  $app = $s.Applications['/']
  if ($null -ne $app) {
    $r.applicationPool = [string]$app.ApplicationPoolName
    try { $r.preloadEnabled = [bool]$app.GetAttributeValue('preloadEnabled') } catch { }
    $vd = $app.VirtualDirectories['/']
    if ($null -ne $vd) { $r.physicalPath = [string]$vd.PhysicalPath }
  }
  $r.bindings = @(foreach ($b in $s.Bindings) {
    $hash = ''
    try { if ($b.CertificateHash) { $hash = -join @($b.CertificateHash | ForEach-Object { $_.ToString('X2') }) } } catch { }
    $flags = 0
    try { $flags = [int]$b.SslFlags } catch { }
    [pscustomobject]@{ protocol = [string]$b.Protocol; bindingInformation = [string]$b.BindingInformation; sslFlags = $flags
      certificateHash = $hash; certificateStoreName = [string]$b.CertificateStoreName }
  })
  $list += [pscustomobject]$r
}
$result = [pscustomobject]@{ sites = $list }`
