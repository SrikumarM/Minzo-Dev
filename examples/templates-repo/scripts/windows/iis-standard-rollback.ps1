# SPDX-License-Identifier: Apache-2.0
#
# Restores the most recent backup taken by iis-standard-deploy.ps1 and restarts the pool.
# Called from the deployment job's on.failure hook on the server that failed.
param(
    [Parameter(Mandatory)] [string] $AppName,
    [string] $BackupRoot = 'D:\ci-backups'
)
$ErrorActionPreference = 'Stop'
Import-Module WebAdministration

$site = Get-Website -Name $AppName
if (-not $site) { throw "IIS site '$AppName' not found" }
$path = [Environment]::ExpandEnvironmentVariables($site.physicalPath)
$pool = $site.applicationPool

$latest = Get-ChildItem -LiteralPath (Join-Path $BackupRoot $AppName) -Filter *.zip -ErrorAction SilentlyContinue |
    Sort-Object Name -Descending | Select-Object -First 1
if (-not $latest) { throw "No backup found for $AppName under $BackupRoot" }

if ((Get-WebAppPoolState -Name $pool).Value -ne 'Stopped') { Stop-WebAppPool -Name $pool }
Start-Sleep -Seconds 2
Get-ChildItem -LiteralPath $path -Force | Remove-Item -Recurse -Force
Expand-Archive -LiteralPath $latest.FullName -DestinationPath $path -Force
Start-WebAppPool -Name $pool

Write-Host "##ci[task.logissue type=warning]Rolled back $AppName to backup $($latest.Name)"
