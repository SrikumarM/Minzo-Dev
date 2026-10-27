#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Installs ci-agent on this Linux machine as a systemd service. Run as root, from this folder
# (it uses ci-agent-linux-amd64 next to it or in dist/, or downloads it from the server):
#   sudo ./install-agent.sh https://ci.internal.lan rt_... linux-pool [agent-name]
# Build the binaries first (static, no cgo), from the folder holding go.mod:
#   CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ci-agent-linux-amd64 ./cmd/ci-agent
#   CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ci-agent-windows-amd64.exe ./cmd/ci-agent
# (or run them in the golang:1.27 image). Add -X github.com/batikair/pipelines/internal/version.Version=1.2.3
# to -ldflags to stamp a version. Copy the same two files to the server repository's agents/ folder.
# Needs git 2.31 or later and bash; python on PATH for PythonRun@1; docker for container jobs.
set -euo pipefail
[ "$#" -ge 3 ] || { echo "usage: $0 <server url> <registration token> <pool> [agent name]" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
url="${1%/}"
token="$2"
pool="$3"
name="${4:-$(hostname)}"
here="$(cd "$(dirname "$0")" && pwd)"

command -v git >/dev/null || echo "warning: git is not installed" >&2

# next to this script, or in dist/ where make cross puts it
bin=""
for f in "$here/ci-agent-linux-amd64" "$here/dist/ci-agent-linux-amd64"; do
	[ -f "$f" ] && { bin="$f"; break; }
done
if [ -n "$bin" ]; then
	install -m 0755 "$bin" /usr/local/bin/ci-agent
else
	curl -fsSL "$url/download/ci-agent-linux-amd64" -o /usr/local/bin/ci-agent
	chmod 0755 /usr/local/bin/ci-agent
fi

/usr/local/bin/ci-agent configure --url "$url" --token "$token" --pool "$pool" --name "$name"
/usr/local/bin/ci-agent service install
systemctl enable --now ci-agent
systemctl --no-pager status ci-agent
