<powershell>
# SPDX-License-Identifier: Apache-2.0
#
# Windows agent bootstrap (IIS servers). The <powershell> wrapper is the EC2 user-data
# convention; remove it for other launchers. The agent registers itself into the pool
# and environment below and runs as a Windows service (LocalSystem, needed for IIS
# management). The server never logs in to this machine.
#
# Use a short-lived, max-uses registration token scoped to this pool/environment.
$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$url   = 'https://ci.example.internal'
$token = 'rt_REPLACE_ME'
# Only Administrators can write under Program Files, so no other user can replace the binary
# the LocalSystem service runs.
$agentDir = 'C:\Program Files\ci-agent'

New-Item -ItemType Directory -Force -Path $agentDir | Out-Null
Invoke-WebRequest -UseBasicParsing "$url/download/ci-agent-windows-amd64.exe" -OutFile "$agentDir\ci-agent.exe"

& "$agentDir\ci-agent.exe" configure --url $url --token $token `
    --pool windows-iis-prod --environment production --tags 'iis,web' `
    --work 'D:\ci\_work'
if ($LASTEXITCODE -ne 0) { throw "ci-agent configure failed ($LASTEXITCODE)" }

& "$agentDir\ci-agent.exe" service install
if ($LASTEXITCODE -ne 0) { throw "ci-agent service install failed ($LASTEXITCODE)" }
Start-Service ci-agent
</powershell>
