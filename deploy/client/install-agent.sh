#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Installs the Minzo Dev agent (minzo-client) on this Linux machine as a systemd service. Run as root,
# from this folder (it uses minzo-client-linux-amd64 next to it or in dist/, or downloads it from the
# server):
#   sudo ./install-agent.sh https://ci.internal.lan mz_... linux-pool [agent-name]
# Pass the token as "-" to read it from stdin instead, so it is not in the process arguments or the
# sudo log (echo "$MZ_TOKEN" | sudo ./install-agent.sh https://ci.internal.lan - linux-pool).
# Build the binaries first with build-agents.sh in this folder (static, no cgo, version 1.0.0 unless
# VERSION is set; the Windows one carries its version details):
#   docker run --rm -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
# It writes minzo-client-linux-amd64 and minzo-client-windows-amd64.exe here. Copy the same two files to
# the server repository's agents/ folder.
# Needs git 2.31 or later and bash; python on PATH for PythonRun@1; docker for container jobs.
set -euo pipefail
url="${1-}"
token="${2-}"
pool="${3-}"
name="${4-}"

# Azure-DevOps-style fallback: with a required value missing on a terminal, prompt for it; with no
# terminal (cloud-init/user-data) fail as before, so an unattended install never hangs on a prompt.
if { [ -z "$url" ] || [ -z "$token" ] || [ -z "$pool" ]; } && [ ! -t 0 ]; then
	echo "usage: $0 <server url> <registration token> <pool> [agent name]" >&2
	exit 2
fi
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
[ "$token" = - ] && IFS= read -r token   # read the token from stdin: keep it out of argv and sudo logs
if [ -z "$url" ] || [ -z "$token" ] || [ -z "$pool" ]; then
	[ -n "$url" ]  || read -rp "Server URL: " url
	[ -n "$pool" ] || read -rp "Pool: " pool
	[ "$#" -ge 4 ] || read -rp "Agent name [$(hostname)]: " name
	[ -n "$token" ] || { read -rsp "Registration token: " token; echo; }   # hidden, never on the command line
fi
url="${url%/}"
name="${name:-$(hostname)}"
{ [ -n "$url" ] && [ -n "$token" ] && [ -n "$pool" ]; } || { echo "server url, registration token and pool are required" >&2; exit 2; }
here="$(cd "$(dirname "$0")" && pwd)"

command -v git >/dev/null || echo "warning: git is not installed" >&2

# next to this script, or in dist/ where make cross puts it
bin=""
for f in "$here/minzo-client-linux-amd64" "$here/dist/minzo-client-linux-amd64"; do
	[ -f "$f" ] && { bin="$f"; break; }
done
install_dir=/opt/minzo
mkdir -p "$install_dir"
if [ -n "$bin" ]; then
	install -m 0755 "$bin" "$install_dir/minzo-client"
else
	curl -fsSL "$url/download/minzo-client-linux-amd64" -o "$install_dir/minzo-client"
	expected="$(curl -fsSL "$url/download/minzo-client-linux-amd64.sha256" | awk '{print $1}')"
	actual="$(sha256sum "$install_dir/minzo-client" | awk '{print $1}')"
	[ "$actual" = "$expected" ] || { echo "Minzo Dev download checksum mismatch" >&2; exit 1; }
	chmod 0755 "$install_dir/minzo-client"
fi

# MINZO_TOKEN keeps the token out of configure's argv (/proc/<pid>/cmdline is world-readable).
MINZO_TOKEN="$token" "$install_dir/minzo-client" configure --url "$url" --pool "$pool" --name "$name"
"$install_dir/minzo-client" service install
# The service account may replace only this product directory during a verified self-update.
chown minzo:minzo "$install_dir"
systemctl enable --now minzo
systemctl --no-pager status minzo
