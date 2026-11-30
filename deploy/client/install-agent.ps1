# SPDX-License-Identifier: Apache-2.0
#
# Installs the Minzo Dev agent (minzo-client.exe) on this Windows machine as a service. Run it in an
# elevated PowerShell, from this folder (it uses minzo-client-windows-amd64.exe next to it or in dist\,
# or downloads it from the server):
#   .\install-agent.ps1 -Url https://ci.internal.lan -Token mz_... -Pool windows
# Set $env:MINZO_TOKEN instead of -Token to keep the token out of the command line.
# Build the binaries first with build-agents.sh, as the top of install-agent.sh shows (it writes
# minzo-client-linux-amd64 and minzo-client-windows-amd64.exe next to go.mod).
# The agent embeds MinGit, so checkout works with no Git install. Install Git for Windows 2.31+ only
# if you want BashScript@1 (its bash), or to use your own git instead of the bundled one.
param(
    [Parameter(Mandatory)][string]$Url,
    [string]$Token = $env:MINZO_TOKEN,
    [Parameter(Mandatory)][string]$Pool,
    [string]$Name = $env:COMPUTERNAME,
    [string]$Work = 'C:\ProgramData\minzo\work',
    [string]$Environment = '',
    [string]$Tags = '',
    [switch]$InsecureDev
)
$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run this script in an elevated PowerShell (Run as administrator).' }
if (-not $Token) { throw 'Pass -Token or set $env:MINZO_TOKEN with the registration token.' }
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { Write-Host 'No git on PATH; the agent will use its bundled MinGit for checkout. Install Git for Windows 2.31+ only for BashScript@1.' }

# Only Administrators can write under Program Files, so no other user can replace the binary the
# LocalSystem service runs.
$dir = 'C:\Program Files\Minzo'
$exe = Join-Path $dir 'minzo-client.exe'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
# next to this script, or in dist\ where make cross puts it
$local = @((Join-Path $PSScriptRoot 'minzo-client-windows-amd64.exe'), (Join-Path $PSScriptRoot 'dist\minzo-client-windows-amd64.exe')) | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($local) { Copy-Item $local $exe -Force }
else {
    Invoke-WebRequest -UseBasicParsing "$Url/download/minzo-client-windows-amd64.exe" -OutFile $exe
    $expected = ((Invoke-WebRequest -UseBasicParsing "$Url/download/minzo-client-windows-amd64.exe.sha256").Content -split '\s+')[0].ToLowerInvariant()
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash.ToLowerInvariant()
    if ($actual -ne $expected) { Remove-Item -LiteralPath $exe -Force; throw 'Minzo Dev download checksum mismatch.' }
}

# MINZO_TOKEN keeps the token out of configure's command line; clear it again when configure returns.
$cfg = @('configure', '--url', $Url, '--pool', $Pool, '--name', $Name, '--work', $Work)
if ($Environment) { $cfg += @('--environment', $Environment) }
if ($Tags) { $cfg += @('--tags', $Tags) }
if ($InsecureDev) { $cfg += '--insecure-dev' }
try {
    $env:MINZO_TOKEN = $Token
    & $exe @cfg
} finally {
    Remove-Item Env:MINZO_TOKEN -ErrorAction SilentlyContinue
}
if ($LASTEXITCODE -ne 0) { throw "minzo-client configure failed ($LASTEXITCODE)" }

& $exe service install
if ($LASTEXITCODE -ne 0) { throw "minzo-client service install failed ($LASTEXITCODE)" }
Start-Service minzo
Get-Service minzo
