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
$token = 'mz_REPLACE_ME'
# Only Administrators can write under Program Files, so no other user can replace the binary
# the LocalSystem service runs.
$agentDir = 'C:\Program Files\Minzo'

New-Item -ItemType Directory -Force -Path $agentDir | Out-Null
$agentExe = "$agentDir\minzo-client.exe"
Invoke-WebRequest -UseBasicParsing "$url/download/minzo-client-windows-amd64.exe" -OutFile $agentExe
$expected = ((Invoke-WebRequest -UseBasicParsing "$url/download/minzo-client-windows-amd64.exe.sha256").Content -split '\s+')[0].ToLowerInvariant()
$actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $agentExe).Hash.ToLowerInvariant()
if ($actual -ne $expected) { Remove-Item -LiteralPath $agentExe -Force; throw 'Minzo Dev download checksum mismatch.' }

# MINZO_TOKEN keeps the token out of configure's command line; clear it again when configure returns.
try {
    $env:MINZO_TOKEN = $token
    & $agentExe configure --url $url `
        --pool windows-iis-prod --environment production --tags 'iis,web' `
        --work 'D:\ci\_work'
} finally {
    Remove-Item Env:MINZO_TOKEN -ErrorAction SilentlyContinue
}
if ($LASTEXITCODE -ne 0) { throw "minzo-client configure failed ($LASTEXITCODE)" }

& $agentExe service install
if ($LASTEXITCODE -ne 0) { throw "minzo-client service install failed ($LASTEXITCODE)" }
Start-Service minzo
</powershell>
