#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Installs the AgentHall agent (minzo-client) on this Linux machine as a systemd service. Run as root,
# from this folder (it uses minzo-client-linux-amd64 next to it or in dist/, or downloads it from the
# server):
#   sudo ./install-agent.sh https://ci.internal.lan rt_... linux-pool [agent-name]
# Build the binaries first with build-agents.sh in this folder (static, no cgo, version 1.0.0 unless
# VERSION is set; the Windows one carries its version details):
#   docker run --rm -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
# It writes minzo-client-linux-amd64 and minzo-client-windows-amd64.exe here. Copy the same two files to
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
for f in "$here/minzo-client-linux-amd64" "$here/dist/minzo-client-linux-amd64"; do
	[ -f "$f" ] && { bin="$f"; break; }
done
# An agent installed under an earlier name: stop and remove its service, and keep its config so the
# new folder starts from it. configure below registers again under the same name. ci-agent is the
# name before AgentHall (ADR 0032), agenthall the one before Minzo Dev; newest first, so its config
# wins. Left in place, the old unit keeps polling with the same credential beside the new one.
for old in agenthall ci-agent; do
	if [ -f "/etc/systemd/system/$old.service" ]; then
		systemctl disable --now "$old" || true
		rm -f "/etc/systemd/system/$old.service"
		systemctl daemon-reload
	fi
	if [ -f "/etc/$old/agent.json" ] && [ ! -e /etc/minzo/agent.json ]; then
		mkdir -p /etc/minzo && cp -a "/etc/$old/." /etc/minzo/
	fi
done
install_dir=/opt/minzo
mkdir -p "$install_dir"
if [ -n "$bin" ]; then
	install -m 0755 "$bin" "$install_dir/minzo-client"
else
	curl -fsSL "$url/download/minzo-client-linux-amd64" -o "$install_dir/minzo-client"
	expected="$(curl -fsSL "$url/download/minzo-client-linux-amd64.sha256" | awk '{print $1}')"
	actual="$(sha256sum "$install_dir/minzo-client" | awk '{print $1}')"
	[ "$actual" = "$expected" ] || { echo "AgentHall download checksum mismatch" >&2; exit 1; }
	chmod 0755 "$install_dir/minzo-client"
fi

"$install_dir/minzo-client" configure --url "$url" --token "$token" --pool "$pool" --name "$name"
"$install_dir/minzo-client" service install
# The service account may replace only this product directory during a verified self-update.
chown minzo:minzo "$install_dir"
systemctl enable --now minzo
systemctl --no-pager status minzo
