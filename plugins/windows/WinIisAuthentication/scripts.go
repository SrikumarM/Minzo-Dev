// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They use the
// configuration API of IIS (Microsoft.Web.Administration) through Get-IISServerManager, so a change is
// one commit: a list of providers is never left half written.
const (
	// readScript reports the site and application, whether the method's module is installed, and the
	// section as IIS uses it (web.config included) and as applicationHost.config alone holds it.
	readScript = `function Read-MzAuth($sec) {
  $o = [ordered]@{ enabled = [bool]$sec.GetAttributeValue('enabled') }
  if ($params.windows) {
    $o.providers = @($sec.GetCollection('providers') | ForEach-Object { [string]$_.GetAttributeValue('value') })
    $o.useKernelMode = [bool]$sec.GetAttributeValue('useKernelMode')
    $a = $sec.GetChildElement('extendedProtection').GetAttribute('tokenChecking')
    $v = $a.Value
    # An enum can come back as its number; the schema gives its name.
    if ($v -isnot [string]) { foreach ($e in $a.Schema.GetEnumValues()) { if ($e.Value -eq $v) { $v = $e.Name } } }
    $o.tokenChecking = [string]$v
  }
  [pscustomobject]$o
}
$sm = Get-IISServerManager
$site = @($sm.Sites | Where-Object { $_.Name -eq $params.site }) | Select-Object -First 1
$result = [pscustomobject]@{ site = [bool]$site; app = $false; siteName = ''; appPath = ''; installed = $false; effective = $null; host = $null }
if ($site) {
  $app = @($site.Applications | Where-Object { $_.Path -eq $params.path }) | Select-Object -First 1
  if ($app) {
    $hostConfig = $sm.GetApplicationHostConfiguration()
    $mods = @($hostConfig.GetSection('system.webServer/globalModules').GetCollection() | ForEach-Object { [string]$_.GetAttributeValue('name') })
    $result.app = $true
    $result.siteName = [string]$site.Name
    $result.appPath = [string]$app.Path
    # The location as IIS spells it, so the tag that is there is the one read.
    $loc = $result.siteName
    if ($result.appPath -ne '/') { $loc += $result.appPath }
    $result.installed = $mods -contains $params.module
    $result.effective = Read-MzAuth $sm.GetWebConfiguration($result.siteName, $result.appPath).GetSection($params.section)
    $result.host = Read-MzAuth $hostConfig.GetSection($params.section, $loc)
  }
}`

	// applyScript writes the values given in $params.set into applicationHost.config, at the location of
	// the site or application, as these sections are locked for web.config files by default.
	applyScript = `$sm = Get-IISServerManager
$sec = $sm.GetApplicationHostConfiguration().GetSection($params.section, $params.location)
$s = $params.set
if ($null -ne $s.enabled) { $sec.SetAttributeValue('enabled', [bool]$s.enabled) }
if ($null -ne $s.useKernelMode) { $sec.SetAttributeValue('useKernelMode', [bool]$s.useKernelMode) }
if ($s.tokenChecking) { $sec.GetChildElement('extendedProtection').SetAttributeValue('tokenChecking', [string]$s.tokenChecking) }
if ($null -ne $s.providers) {
  $c = $sec.GetCollection('providers')
  $c.Clear()
  foreach ($v in @($s.providers)) {
    $e = $c.CreateElement('add')
    $e.SetAttributeValue('value', [string]$v)
    $null = $c.Add($e)
  }
}
$sm.CommitChanges()`
)
