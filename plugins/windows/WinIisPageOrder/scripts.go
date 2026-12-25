// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They use the
// configuration API of IIS (Microsoft.Web.Administration) through Get-IISServerManager, so the list is
// cleared and filled in one commit and never left half written.
const (
	// readScript reports the site and application, and the defaultDocument section as IIS uses it
	// (web.config included) and as applicationHost.config alone holds it.
	readScript = `function Read-MzDocs($sec) {
  [pscustomobject]@{ enabled = [bool]$sec.GetAttributeValue('enabled')
    files = @($sec.GetCollection('files') | ForEach-Object { [string]$_.GetAttributeValue('value') }) }
}
$sm = Get-IISServerManager
$site = @($sm.Sites | Where-Object { $_.Name -eq $params.site }) | Select-Object -First 1
$result = [pscustomobject]@{ site = [bool]$site; app = $false; siteName = ''; appPath = ''; effective = $null; host = $null }
if ($site) {
  $app = @($site.Applications | Where-Object { $_.Path -eq $params.path }) | Select-Object -First 1
  if ($app) {
    $result.app = $true
    $result.siteName = [string]$site.Name
    $result.appPath = [string]$app.Path
    # The location as IIS spells it, so the tag that is there is the one read.
    $loc = $result.siteName
    if ($result.appPath -ne '/') { $loc += $result.appPath }
    $result.effective = Read-MzDocs $sm.GetWebConfiguration($result.siteName, $result.appPath).GetSection('system.webServer/defaultDocument')
    $result.host = Read-MzDocs $sm.GetApplicationHostConfiguration().GetSection('system.webServer/defaultDocument', $loc)
  }
}`

	// applyScript replaces the list in applicationHost.config at the location of the site or application.
	// Clear writes a <clear/>, so the list no longer adds to the inherited one.
	applyScript = `$sm = Get-IISServerManager
$c = $sm.GetApplicationHostConfiguration().GetSection('system.webServer/defaultDocument', $params.location).GetCollection('files')
$c.Clear()
foreach ($v in @($params.files)) {
  $e = $c.CreateElement('add')
  $e.SetAttributeValue('value', [string]$v)
  $null = $c.Add($e)
}
$sm.CommitChanges()`
)
