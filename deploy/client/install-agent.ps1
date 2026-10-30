# SPDX-License-Identifier: Apache-2.0
#
# Installs the AgentHall agent (Agenthall.exe) on this Windows machine as a service. Run it in an
# elevated PowerShell, from this folder (it uses Agenthall-windows-amd64.exe next to it or in dist\,
# or downloads it from the server):
#   .\install-agent.ps1 -Url https://ci.internal.lan -Token rt_... -Pool windows
# Build the binaries first with build-agents.sh, as the top of install-agent.sh shows (it writes
# Agenthall-linux-amd64 and Agenthall-windows-amd64.exe next to go.mod).
# Git for Windows 2.31 or later must be on PATH (checkout, and bash for BashScript@1).
param(
    [Parameter(Mandatory)][string]$Url,
    [Parameter(Mandatory)][string]$Token,
    [Parameter(Mandatory)][string]$Pool,
    [string]$Name = $env:COMPUTERNAME,
    [string]$Work = 'C:\ProgramData\agenthall\work',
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
$dir = 'C:\Program Files\AgentHall'
$exe = Join-Path $dir 'Agenthall.exe'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
# next to this script, or in dist\ where make cross puts it
$local = @((Join-Path $PSScriptRoot 'Agenthall-windows-amd64.exe'), (Join-Path $PSScriptRoot 'dist\Agenthall-windows-amd64.exe')) | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($local) { Copy-Item $local $exe -Force }
else {
    Invoke-WebRequest -UseBasicParsing "$Url/download/Agenthall-windows-amd64.exe" -OutFile $exe
    $expected = ((Invoke-WebRequest -UseBasicParsing "$Url/download/Agenthall-windows-amd64.exe.sha256").Content -split '\s+')[0].ToLowerInvariant()
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash.ToLowerInvariant()
    if ($actual -ne $expected) { Remove-Item -LiteralPath $exe -Force; throw 'AgentHall download checksum mismatch.' }
}

$cfg = @('configure', '--url', $Url, '--token', $Token, '--pool', $Pool, '--name', $Name, '--work', $Work)
if ($Environment) { $cfg += @('--environment', $Environment) }
if ($Tags) { $cfg += @('--tags', $Tags) }
if ($InsecureDev) { $cfg += '--insecure-dev' }
& $exe @cfg
if ($LASTEXITCODE -ne 0) { throw "Agenthall configure failed ($LASTEXITCODE)" }

& $exe service install
if ($LASTEXITCODE -ne 0) { throw "Agenthall service install failed ($LASTEXITCODE)" }
Start-Service agenthall
Get-Service agenthall
