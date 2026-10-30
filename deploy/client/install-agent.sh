#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Installs the AgentHall agent (Agenthall) on this Linux machine as a systemd service. Run as root,
# from this folder (it uses Agenthall-linux-amd64 next to it or in dist/, or downloads it from the
# server):
#   sudo ./install-agent.sh https://ci.internal.lan rt_... linux-pool [agent-name]
# Build the binaries first with build-agents.sh in this folder (static, no cgo, version 1.0.0 unless
# VERSION is set; the Windows one carries its version details):
#   docker run --rm -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
# It writes Agenthall-linux-amd64 and Agenthall-windows-amd64.exe here. Copy the same two files to
# the server repository's agents/ folder.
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
for f in "$here/Agenthall-linux-amd64" "$here/dist/Agenthall-linux-amd64"; do
	[ -f "$f" ] && { bin="$f"; break; }
done
install_dir=/opt/agenthall
mkdir -p "$install_dir"
if [ -n "$bin" ]; then
	install -m 0755 "$bin" "$install_dir/Agenthall"
else
	curl -fsSL "$url/download/Agenthall-linux-amd64" -o "$install_dir/Agenthall"
	expected="$(curl -fsSL "$url/download/Agenthall-linux-amd64.sha256" | awk '{print $1}')"
	actual="$(sha256sum "$install_dir/Agenthall" | awk '{print $1}')"
	[ "$actual" = "$expected" ] || { echo "AgentHall download checksum mismatch" >&2; exit 1; }
	chmod 0755 "$install_dir/Agenthall"
fi

"$install_dir/Agenthall" configure --url "$url" --token "$token" --pool "$pool" --name "$name"
"$install_dir/Agenthall" service install
# The service account may replace only this product directory during a verified self-update.
chown agenthall:agenthall "$install_dir"
systemctl enable --now agenthall
systemctl --no-pager status agenthall
