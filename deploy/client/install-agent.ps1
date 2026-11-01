# SPDX-License-Identifier: Apache-2.0
#
# Installs the AgentHall agent (agenthall-client.exe) on this Windows machine as a service. Run it in an
# elevated PowerShell, from this folder (it uses agenthall-client-windows-amd64.exe next to it or in dist\,
# or downloads it from the server):
#   .\install-agent.ps1 -Url https://ci.internal.lan -Token rt_... -Pool windows
# Build the binaries first with build-agents.sh, as the top of install-agent.sh shows (it writes
# agenthall-client-linux-amd64 and agenthall-client-windows-amd64.exe next to go.mod).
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
$exe = Join-Path $dir 'agenthall-client.exe'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
# next to this script, or in dist\ where make cross puts it
$local = @((Join-Path $PSScriptRoot 'agenthall-client-windows-amd64.exe'), (Join-Path $PSScriptRoot 'dist\agenthall-client-windows-amd64.exe')) | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($local) { Copy-Item $local $exe -Force }
else {
    Invoke-WebRequest -UseBasicParsing "$Url/download/agenthall-client-windows-amd64.exe" -OutFile $exe
    $expected = ((Invoke-WebRequest -UseBasicParsing "$Url/download/agenthall-client-windows-amd64.exe.sha256").Content -split '\s+')[0].ToLowerInvariant()
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash.ToLowerInvariant()
    if ($actual -ne $expected) { Remove-Item -LiteralPath $exe -Force; throw 'AgentHall download checksum mismatch.' }
}

# An agent installed before the rename to AgentHall (ADR 0032): stop and delete its service, and keep
# its config so the new folder starts from it. configure below registers again under the same name.
if (Get-Service ci-agent -ErrorAction SilentlyContinue) {
    Stop-Service ci-agent -Force
    & sc.exe delete ci-agent | Out-Null
}
$oldCfg = 'C:\ProgramData\ci-agent'; $newCfg = 'C:\ProgramData\agenthall'
if ((Test-Path "$oldCfg\agent.json") -and -not (Test-Path "$newCfg\agent.json")) {
    New-Item -ItemType Directory -Force -Path $newCfg | Out-Null
    Copy-Item "$oldCfg\*" $newCfg -Recurse -Force
}

$cfg = @('configure', '--url', $Url, '--token', $Token, '--pool', $Pool, '--name', $Name, '--work', $Work)
if ($Environment) { $cfg += @('--environment', $Environment) }
if ($Tags) { $cfg += @('--tags', $Tags) }
if ($InsecureDev) { $cfg += '--insecure-dev' }
& $exe @cfg
if ($LASTEXITCODE -ne 0) { throw "agenthall-client configure failed ($LASTEXITCODE)" }

& $exe service install
if ($LASTEXITCODE -ne 0) { throw "agenthall-client service install failed ($LASTEXITCODE)" }
Start-Service agenthall
Get-Service agenthall
