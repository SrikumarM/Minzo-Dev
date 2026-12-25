// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They use
// IISAdministration's Get-IISServerManager: the site is looked up by its exact name, never as a
// provider path, and the changes are saved with CommitChanges, which also writes the certificate of
// an https binding to HTTP.sys.
const (
	readScript = `$sm = Get-IISServerManager
$name = [string]$params.name
$s = $sm.Sites[$name]
$r = [ordered]@{ exists = $false; id = 0; state = ''; physicalPath = ''; expandedPath = ''; applicationPool = ''
  preloadEnabled = $false; bindings = @(); poolExists = $false; idOwner = ''; folderExists = $false }
if ($params.physicalPath) {
  $r.folderExists = Test-Path -LiteralPath ([Environment]::ExpandEnvironmentVariables([string]$params.physicalPath)) -PathType Container
}
if ($params.pool) { $r.poolExists = ($null -ne $sm.ApplicationPools[[string]$params.pool]) }
if ([int64]$params.id -gt 0) {
  $o = @($sm.Sites | Where-Object { $_.Id -eq [int64]$params.id -and $_.Name -ne $name }) | Select-Object -First 1
  if ($o) { $r.idOwner = [string]$o.Name }
}
if ($null -ne $s) {
  $r.exists = $true
  $r.id = [int64]$s.Id
  try { $r.state = [string]$s.State } catch { $r.state = 'Unknown' }
  $app = $s.Applications['/']
  if ($null -ne $app) {
    $r.applicationPool = [string]$app.ApplicationPoolName
    try { $r.preloadEnabled = [bool]$app.GetAttributeValue('preloadEnabled') } catch { }
    $vd = $app.VirtualDirectories['/']
    if ($null -ne $vd) {
      $r.physicalPath = [string]$vd.PhysicalPath
      $r.expandedPath = [Environment]::ExpandEnvironmentVariables($r.physicalPath)
    }
  }
  $r.bindings = @(foreach ($b in $s.Bindings) {
    $hash = ''
    try { if ($b.CertificateHash) { $hash = -join @($b.CertificateHash | ForEach-Object { $_.ToString('X2') }) } } catch { }
    $flags = 0
    try { $flags = [int]$b.SslFlags } catch { }
    [pscustomobject]@{ protocol = [string]$b.Protocol; bindingInformation = [string]$b.BindingInformation; sslFlags = $flags
      certificateHash = $hash; certificateStoreName = [string]$b.CertificateStoreName }
  })
}
$result = [pscustomobject]$r`

	// applyScript makes one change, picked from this fixed list, with the arguments the task built.
	applyScript = `function Add-MzBinding($site, $b) {
  if ($b.certificateHash) {
    $hex = [string]$b.certificateHash
    $bytes = New-Object byte[] ($hex.Length / 2)
    for ($i = 0; $i -lt $bytes.Length; $i++) { $bytes[$i] = [Convert]::ToByte($hex.Substring(2 * $i, 2), 16) }
    $x = $site.Bindings.Add([string]$b.bindingInformation, $bytes, [string]$b.certificateStoreName)
  } else {
    $x = $site.Bindings.Add([string]$b.bindingInformation, [string]$b.protocol)
  }
  if ([int]$b.sslFlags -ne 0) { $x.SslFlags = [int]$b.sslFlags }
}
$sm = Get-IISServerManager
$a = $params.args
$name = [string]$a.name
$s = $sm.Sites[$name]
if ($null -eq $s -and $params.op -ne 'create' -and $params.op -ne 'remove') { throw ('the site ' + $name + ' does not exist') }
switch ([string]$params.op) {
  'create' {
    if ($null -ne $s) { throw ('the site ' + $name + ' exists already') }
    # Sites.Add needs one binding; it is replaced by the asked ones before anything is saved.
    $s = $sm.Sites.Add($name, 'http', '*:80:', [string]$a.physicalPath)
    $s.Bindings.Clear()
    foreach ($b in @($a.bindings)) { if ($null -ne $b) { Add-MzBinding $s $b } }
    if ([int64]$a.id -gt 0) { $s.Id = [int64]$a.id }
    if ($a.applicationPool) { $s.Applications['/'].ApplicationPoolName = [string]$a.applicationPool }
    if ($a.preload) { $s.Applications['/'].SetAttributeValue('preloadEnabled', ([string]$a.preload -eq 'true')) }
    $s.ServerAutoStart = [bool]$a.autoStart
    $sm.CommitChanges()
  }
  'set' {
    $app = $s.Applications['/']
    switch ([string]$a.property) {
      'id' { $s.Id = [int64]$a.value }
      'physicalPath' { $app.VirtualDirectories['/'].PhysicalPath = [string]$a.value }
      'applicationPool' { $app.ApplicationPoolName = [string]$a.value }
      'preloadEnabled' { $app.SetAttributeValue('preloadEnabled', ([string]$a.value -eq 'true')) }
      default { throw ('unknown setting ' + $a.property) }
    }
    $sm.CommitChanges()
  }
  'bindings' {
    foreach ($old in @($a.remove)) {
      if ($null -eq $old) { continue }
      $hit = @($s.Bindings | Where-Object { $_.Protocol -eq $old.protocol -and $_.BindingInformation -eq $old.bindingInformation }) | Select-Object -First 1
      if ($hit) { $s.Bindings.Remove($hit) }
    }
    foreach ($b in @($a.add)) { if ($null -ne $b) { Add-MzBinding $s $b } }
    $sm.CommitChanges()
  }
  'start' { if ([string]$s.State -ne 'Started') { $null = $s.Start() } }
  'stop' { if ([string]$s.State -ne 'Stopped') { $null = $s.Stop() } }
  'restart' { if ([string]$s.State -eq 'Started') { $null = $s.Stop() }; $null = $s.Start() }
  'remove' { if ($null -ne $s) { $sm.Sites.Remove($s); $sm.CommitChanges() } }
  default { throw ('unknown change ' + $params.op) }
}`
)
