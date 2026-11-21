# SPDX-License-Identifier: Apache-2.0
#
# Deploys a zipped site package into an existing IIS site, with a backup first.
# Leaves the app pool STOPPED: the pipeline's routeTraffic hook starts it, then
# postRouteTraffic runs the health check. Runs locally on the target's own agent.
param(
    [Parameter(Mandatory)] [string] $AppName,
    [Parameter(Mandatory)] [string] $PackagePath,
    [string] $BackupRoot = 'D:\ci-backups',
    [int] $RetainBackups = 5,
    [int] $StopTimeoutSeconds = 60
)
$ErrorActionPreference = 'Stop'
Import-Module WebAdministration

if (-not (Test-Path -LiteralPath $PackagePath)) { throw "Package not found: $PackagePath" }
$site = Get-Website -Name $AppName
if (-not $site) { throw "IIS site '$AppName' not found" }
$path = [Environment]::ExpandEnvironmentVariables($site.physicalPath)
$pool = $site.applicationPool

# 1. Backup current content (skipped on first deploy when the folder is empty).
$backupDir = Join-Path $BackupRoot $AppName
New-Item -ItemType Directory -Force -Path $backupDir | Out-Null
if (Get-ChildItem -LiteralPath $path -Force | Select-Object -First 1) {
    $backup = Join-Path $backupDir ('{0:yyyyMMddHHmmss}.zip' -f (Get-Date))
    Compress-Archive -Path (Join-Path $path '*') -DestinationPath $backup
    Write-Host "##mz[task.setvariable variable=backupFile]$backup"
    Write-Host "Backup: $backup"
} else {
    Write-Host 'Site folder empty: no backup taken (first deploy).'
}

# 2. Take the app offline and stop the pool.
Set-Content -LiteralPath (Join-Path $path 'app_offline.htm') -Value 'Deploying...'
if ((Get-WebAppPoolState -Name $pool).Value -ne 'Stopped') { Stop-WebAppPool -Name $pool }
$deadline = (Get-Date).AddSeconds($StopTimeoutSeconds)
while ((Get-WebAppPoolState -Name $pool).Value -ne 'Stopped') {
    if ((Get-Date) -gt $deadline) { throw "App pool '$pool' did not stop within $StopTimeoutSeconds s" }
    Start-Sleep -Seconds 1
}

# 3. Replace content.
Get-ChildItem -LiteralPath $path -Force | Where-Object Name -ne 'app_offline.htm' |
    Remove-Item -Recurse -Force
Expand-Archive -LiteralPath $PackagePath -DestinationPath $path -Force
Remove-Item -LiteralPath (Join-Path $path 'app_offline.htm') -Force

# 4. Prune old backups.
Get-ChildItem -LiteralPath $backupDir -Filter *.zip | Sort-Object Name -Descending |
    Select-Object -Skip $RetainBackups | Remove-Item -Force

Write-Host "Deployed $PackagePath to $AppName ($path). App pool '$pool' left stopped for routeTraffic."
