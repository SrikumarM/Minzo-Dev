# SPDX-License-Identifier: Apache-2.0
#
# Installs the agent on this Windows machine as a service, self-contained in
# this script's own folder (ADR 0066): the binary, _work and the config all live under -Dir, which
# defaults to the folder this script is in. Run it in an elevated PowerShell, from the folder you want
# the agent in (it uses minzo-client-windows-amd64.exe next to this script, or downloads it
# from the server):
#   .\install-agent.ps1 -Url https://ci.internal.lan -Token mz_... -Pool windows [-Tags web,eu]
# Tags are how a deployment to the pool picks this agent. Running this again replaces them, so pass
# them again.
# For a second agent on the same machine, put this script in another folder (or pass -Dir) and run it
# with a different pool or -Name; each folder is its own agent, with its own service <product>.<pool>.<name>.
# The binary is installed as <product>-client.exe, product being the server's branding (minzo
# unbranded), and the agent names its service after it.
# The service account stays LocalSystem, which IIS management needs; LocalSystem reads the per-agent
# folder, so several agents coexist.
# Set $env:MINZO_TOKEN instead of -Token to keep the token out of the command line.
# build-agents.sh builds the files to import under Agent binaries > Versions.
# The agent embeds MinGit, so checkout works with no Git install. Install Git for Windows 2.31+ only
# if you want BashScript@1 (its bash), or to use your own git instead of the bundled one.
[CmdletBinding()]
param(
    [string]$Url,
    [string]$Token = $env:MINZO_TOKEN,
    [string]$Pool,
    [string]$Name = $env:COMPUTERNAME,
    [string]$Dir = $PSScriptRoot,
    [string]$Work = '',
    [string]$Environment = '',
    [string]$Tags = '',
    [switch]$InsecureDev
)
$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run this script in an elevated PowerShell (Run as administrator).' }

# Interactive fallback: prompt for a missing required value on an interactive console; with no
# console (unattended/user-data) the throws below keep the current behaviour, so it never hangs.
if ((-not $Url) -or (-not $Pool) -or (-not $Token)) {
    if ([Environment]::UserInteractive) {
        if (-not $Url)  { $Url  = Read-Host 'Server URL' }
        if (-not $Pool) { $Pool = Read-Host 'Pool' }
        if (-not $PSBoundParameters.ContainsKey('Name')) {
            $answer = Read-Host "Agent name [$Name]"
            if ($answer) { $Name = $answer }
        }
        if (-not $PSBoundParameters.ContainsKey('Tags')) { $Tags = Read-Host 'Tags, separated by commas (optional)' }
        if (-not $Token) {
            $sec = Read-Host 'Registration token' -AsSecureString   # hidden, never on the command line
            $Token = [Runtime.InteropServices.Marshal]::PtrToStringAuto([Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec))
        }
    }
}
if (-not $Url)   { throw 'Pass -Url with the server URL.' }
if (-not $Pool)  { throw 'Pass -Pool with the pool name.' }
if (-not $Token) { throw 'Pass -Token or set $env:MINZO_TOKEN with the registration token.' }
if (-not $Dir)   { throw 'Pass -Dir with the agent folder (it defaults to this script''s folder).' }
$Url = $Url.TrimEnd('/')
# The script downloads the program it runs as Administrator, so it talks to the server over https
# only, before any request; -InsecureDev, which the agent needs for http too, is the one exception.
$parsed = $null
if (-not ([Uri]::TryCreate($Url, [UriKind]::Absolute, [ref]$parsed) -and
        ($parsed.Scheme -eq 'https' -or ($InsecureDev -and $parsed.Scheme -eq 'http')))) {
    throw "The server URL must start with https:// (got: $Url). -InsecureDev allows http:// for development only."
}
# the service starts in another folder, so it needs the full path
$Dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Dir)
if (-not $Work) { $Work = Join-Path $Dir '_work' }
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { Write-Host 'No git on PATH; the agent will use its bundled MinGit for checkout. Install Git for Windows 2.31+ only for BashScript@1.' }

# The agent folder holds the binary, the config and _work; it belongs to the installer, so a verified
# self-update can replace the binary in place.
# The server's product name (GET /api/org/identity), the same rule the agent reads back from its file
# name; minzo when the server is older or cannot be reached.
$product = 'minzo'
try {
    $p = (Invoke-RestMethod -UseBasicParsing -MaximumRedirection 0 -Headers @{ 'X-Requested-With' = 'minzo' } "$Url/api/org/identity").product
    if ($p -cmatch '^[a-z][a-z0-9-]*$') { $product = $p }
} catch {}
$exe = Join-Path $dir "$product-client.exe"
# A folder that already holds an agent keeps its name, so running this again updates that install
# instead of adding a second, differently named agent and service beside it.
$have = Get-ChildItem -LiteralPath $dir -Filter '*-client.exe' -File -ErrorAction SilentlyContinue | Select-Object -First 1
if ($have) { $exe = $have.FullName }
New-Item -ItemType Directory -Force -Path $dir | Out-Null
# A folder installed under another product name (the server was rebranded since): remove that agent's
# service and file first, so the folder never runs two agents on one key.
Get-ChildItem -LiteralPath $dir -Filter '*-client.exe' | Where-Object { $_.FullName -ne $exe } | ForEach-Object {
    try {
        $env:MZ_AGENT_CONFIG_DIR = $dir
        & $_.FullName service uninstall
    } finally {
        Remove-Item Env:MZ_AGENT_CONFIG_DIR -ErrorAction SilentlyContinue
    }
    Remove-Item -LiteralPath $_.FullName -Force
}
# next to this script
$local = Join-Path $PSScriptRoot 'minzo-client-windows-amd64.exe'
if (-not (Test-Path -LiteralPath $local)) { $local = $null }
# The new program is made ready beside the old one, so a bad download does not cost the agent that is there.
$new = "$exe.new"
if ($local -and ((Resolve-Path $local).Path -ne $exe)) { Copy-Item $local $new -Force }
elseif (-not $local) {
    # No redirect is followed: Windows PowerShell would follow one from https to http.
    Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 "$Url/download/minzo-client.exe" -OutFile $new
    $expected = ((Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 "$Url/download/minzo-client.exe.sha256").Content -split '\s+')[0].ToLowerInvariant()
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $new).Hash.ToLowerInvariant()
    if ($actual -ne $expected) { Remove-Item -LiteralPath $new -Force; throw 'Agent download checksum mismatch.' }
}
# Windows locks a program that runs, and a running agent keeps its old key: stop its service, which lets
# its job end first; the end of this script starts it again, and so does an error before that.
$stopped = @()
trap { foreach ($s in $stopped) { Start-Service -Name $s -ErrorAction SilentlyContinue }; break }
if (Test-Path -LiteralPath $exe) {
    $running = (Resolve-Path -LiteralPath $exe).ProviderPath.ToLowerInvariant()
    Get-CimInstance Win32_Service | Where-Object { $_.PathName -and $_.PathName.ToLowerInvariant().Contains($running) } |
        ForEach-Object { $stopped += $_.Name; Stop-Service -Name $_.Name }
}
if (Test-Path -LiteralPath $new) { Move-Item -LiteralPath $new -Destination $exe -Force }

# MZ_AGENT_CONFIG_DIR puts the config in the agent folder, which makes the install self-contained and
# selects the per-agent service; the service bakes the folder in as run --config-dir. MINZO_TOKEN keeps
# the token out of configure's command line; clear both again when configure returns.
$cfg = @('configure', '--url', $Url, '--pool', $Pool, '--name', $Name, '--work', $Work)
if ($Environment) { $cfg += @('--environment', $Environment) }
if ($Tags) { $cfg += @('--tags', $Tags) }
if ($InsecureDev) { $cfg += '--insecure-dev' }
try {
    $env:MINZO_TOKEN = $Token
    $env:MZ_AGENT_CONFIG_DIR = $dir
    & $exe @cfg
    if ($LASTEXITCODE -ne 0) { throw "$product-client configure failed ($LASTEXITCODE)" }
    & $exe service install
    if ($LASTEXITCODE -ne 0) { throw "$product-client service install failed ($LASTEXITCODE)" }
    # The service is named for the product, pool and agent (ADR 0066), so a second agent in another
    # folder has its own service; the agent says the name, so it is built in one place.
    $svc = (& $exe service name)
} finally {
    Remove-Item Env:MINZO_TOKEN -ErrorAction SilentlyContinue
    Remove-Item Env:MZ_AGENT_CONFIG_DIR -ErrorAction SilentlyContinue
}

Start-Service $svc
Get-Service $svc
