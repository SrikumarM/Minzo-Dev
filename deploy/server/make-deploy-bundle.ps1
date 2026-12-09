# SPDX-License-Identifier: Apache-2.0
#
# Archive only the tracked SOURCE of deploy/server, so the destination server extracts it, builds
# the image, and runs the stack itself. It uses `git archive`, which ships only committed files, so
# .env (secrets), web/node_modules, web/dist and bin/ are left out automatically; tls/ ships as an
# empty dir via its .gitkeep.
#
# agents/ ships with exactly two files: install-agent.sh and install-agent.ps1, which the server
# serves at /download for the self-contained install. The bundle takes them from deploy/client at the
# same ref. Each run also copies them into the local agents/ folder when their SHA-256 differs, so a
# local `docker compose up --build` serves the current scripts too. Nothing else in agents/ ships:
# agent binaries are imported on the dashboard (Agent binaries > Versions), never baked into the image.
#
#   # from deploy/server, after committing the source you want to ship:
#   powershell -ExecutionPolicy Bypass -File .\make-deploy-bundle.ps1
#   # a specific commit/tag/branch instead of HEAD:
#   powershell -ExecutionPolicy Bypass -File .\make-deploy-bundle.ps1 -Ref v1.0.0
#
# On the server (Docker + Git Bash installed, registry access to pull golang/node/postgres images):
#   tar xzf minzo-src.tar.gz
#   cd minzo-server
#   # put server.crt and server.key in ./tls   (or run setup.sh with --no-tls behind a proxy)
#   ./setup.sh https://ci.internal.lan:8443
# setup.sh finds no image tar, so it runs `docker compose up -d --build` and builds from this source.

#requires -Version 5.1
[CmdletBinding()]
param(
  [string]$Output = 'minzo-src.tar.gz',   # archive to write (in deploy/server)
  [string]$Ref = 'HEAD'                    # commit, tag or branch to archive
)

$ErrorActionPreference = 'Stop'

# Write the archive beside this script unless an absolute path was given.
if (-not [System.IO.Path]::IsPathRooted($Output)) { $Output = Join-Path $PSScriptRoot $Output }

# Run git from the repo root: from inside deploy/server, git would add the current directory as an
# implicit pathspec and filter the subtree down to nothing.
$top = (git -C $PSScriptRoot rev-parse --show-toplevel).Trim()
if ($LASTEXITCODE -ne 0 -or -not $top) { throw "not a git repository" }

# Sync the two install scripts into agents/: copy when missing or when the SHA-256 differs, so an
# unchanged script is never rewritten. The repo checks text out as LF (.gitattributes), so the copies
# keep LF line endings and the .sh shebang works on Linux.
$client = Join-Path (Split-Path $PSScriptRoot -Parent) 'client'
$agents = Join-Path $PSScriptRoot 'agents'
$scripts = 'install-agent.sh', 'install-agent.ps1'
foreach ($f in $scripts) {
  $src = Join-Path $client $f
  $dst = Join-Path $agents $f
  if (-not (Test-Path -LiteralPath $src)) { throw "missing $src" }
  $srcHash = (Get-FileHash -LiteralPath $src -Algorithm SHA256).Hash
  $dstHash = if (Test-Path -LiteralPath $dst) { (Get-FileHash -LiteralPath $dst -Algorithm SHA256).Hash } else { '' }
  if ($srcHash -ne $dstHash) {
    Copy-Item -LiteralPath $src -Destination $dst -Force
    Write-Host "agents/${f}: updated (sha256 $($srcHash.Substring(0, 12)))"
  } else {
    Write-Host "agents/${f}: up to date"
  }
}

# git archive includes only tracked files at $Ref, so nothing ignored (.env, node_modules, dist,
# bin, agent binaries) can leak in. Paths come out under minzo-server/ so the extract is one tidy folder.
# core.autocrlf=false: on Windows autocrlf=true makes archive rewrite LF blobs to CRLF, which breaks
# the shell scripts' shebang on the Linux server ("/usr/bin/env: bash\r"). Force the raw LF bytes.
# The archive is written as a plain tar first, so the install scripts (gitignored under agents/) can
# be added to it below.
$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("minzo-bundle-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  $base = Join-Path $tmp 'base.tar'
  git -C $top -c core.autocrlf=false -c core.eol=lf archive --format=tar --prefix=minzo-server/ -o $base "${Ref}:deploy/server"
  if ($LASTEXITCODE -ne 0) { throw "git archive failed - commit the source first, or check the ref" }

  # The two scripts come from deploy/client at the same $Ref, placed under agents/, so they ship the
  # committed bytes with git's modes (install-agent.sh 755, never world-writable) like the rest of
  # the bundle. Every other file in agents/ is ignored.
  $agentsTar = Join-Path $tmp 'agents.tar'
  git -C $top -c core.autocrlf=false -c core.eol=lf archive --format=tar --prefix=minzo-server/agents/ -o $agentsTar "${Ref}:deploy/client" @scripts
  if ($LASTEXITCODE -ne 0) { throw "git archive of the install scripts failed - commit deploy/client first, or check the ref" }

  # Windows' bsdtar: @<tar> copies every entry with its mode (so setup.sh stays executable); both
  # archives are merged and gzipped in one pass.
  $tar = Join-Path $env:SystemRoot 'System32\tar.exe'
  if (-not (Test-Path -LiteralPath $tar)) { throw "tar.exe not found at $tar (needs Windows 10 1803 or later)" }
  & $tar -czf $Output "@$base" "@$agentsTar"
  if ($LASTEXITCODE -ne 0) { throw "tar failed adding the install scripts" }
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}

$size = '{0:N1} MB' -f ((Get-Item -LiteralPath $Output).Length / 1MB)
Write-Host "done: $Output ($size)"
Write-Host "server: tar xzf $Output  ->  cd minzo-server  ->  put certs in ./tls  ->  ./setup.sh https://<host>:8443"
