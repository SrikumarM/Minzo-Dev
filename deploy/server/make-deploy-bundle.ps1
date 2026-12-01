# SPDX-License-Identifier: Apache-2.0
#
# Archive only the tracked SOURCE of deploy/server, so the destination server extracts it, builds
# the image, and runs the stack itself. It uses `git archive`, which ships only committed files, so
# .env (secrets), web/node_modules, web/dist and bin/ are left out automatically; agents/ and tls/
# ship as empty dirs via their .gitkeep.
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

# git archive includes only tracked files at $Ref, so nothing ignored (.env, node_modules, dist,
# bin) can leak in. Paths come out under minzo-server/ so the extract is one tidy folder.
# core.autocrlf=false: on Windows autocrlf=true makes archive rewrite LF blobs to CRLF, which breaks
# the shell scripts' shebang on the Linux server ("/usr/bin/env: bash\r"). Force the raw LF bytes.
git -C $top -c core.autocrlf=false -c core.eol=lf archive --format=tar.gz --prefix=minzo-server/ -o $Output "${Ref}:deploy/server"
if ($LASTEXITCODE -ne 0) { throw "git archive failed - commit the source first, or check the ref" }

$size = '{0:N1} MB' -f ((Get-Item -LiteralPath $Output).Length / 1MB)
Write-Host "done: $Output ($size)"
Write-Host "server: tar xzf $Output  ->  cd minzo-server  ->  put certs in ./tls  ->  ./setup.sh https://<host>:8443"
