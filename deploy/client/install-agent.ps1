# SPDX-License-Identifier: Apache-2.0
#
# Installs ci-agent on this Windows machine as a service. Run it in an elevated PowerShell, from
# this folder (it uses ci-agent-windows-amd64.exe next to it or in dist\, or downloads it from the server):
#   .\install-agent.ps1 -Url https://ci.internal.lan -Token rt_... -Pool windows
# Build the binaries first with the commands at the top of install-agent.sh (they write
# ci-agent-linux-amd64 and ci-agent-windows-amd64.exe next to go.mod).
# Git for Windows 2.31 or later must be on PATH (checkout, and bash for BashScript@1).
param(
    [Parameter(Mandatory)][string]$Url,
    [Parameter(Mandatory)][string]$Token,
    [Parameter(Mandatory)][string]$Pool,
    [string]$Name = $env:COMPUTERNAME,
    [string]$Work = 'C:\ProgramData\ci-agent\work',
    [string]$Environment = '',
    [string]$Tags = '',
    [switch]$InsecureDev
)
$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run this script in an elevated PowerShell (Run as administrator).' }
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { Write-Warning 'git is not on PATH: install Git for Windows 2.31 or later.' }

# Only Administrators can write under Program Files, so no other user can replace the binary the
# LocalSystem service runs.
$dir = 'C:\Program Files\ci-agent'
$exe = Join-Path $dir 'ci-agent.exe'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
# next to this script, or in dist\ where make cross puts it
$local = @((Join-Path $PSScriptRoot 'ci-agent-windows-amd64.exe'), (Join-Path $PSScriptRoot 'dist\ci-agent-windows-amd64.exe')) | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($local) { Copy-Item $local $exe -Force }
else { Invoke-WebRequest -UseBasicParsing "$Url/download/ci-agent-windows-amd64.exe" -OutFile $exe }

$cfg = @('configure', '--url', $Url, '--token', $Token, '--pool', $Pool, '--name', $Name, '--work', $Work)
if ($Environment) { $cfg += @('--environment', $Environment) }
if ($Tags) { $cfg += @('--tags', $Tags) }
if ($InsecureDev) { $cfg += '--insecure-dev' }
& $exe @cfg
if ($LASTEXITCODE -ne 0) { throw "ci-agent configure failed ($LASTEXITCODE)" }

& $exe service install
if ($LASTEXITCODE -ne 0) { throw "ci-agent service install failed ($LASTEXITCODE)" }
Start-Service ci-agent
Get-Service ci-agent
