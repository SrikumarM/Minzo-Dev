#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Installs the agent on this Linux machine as a systemd service, self-contained
# in this script's own folder (ADR 0066): the binary, _work and the config all live here, owned by and
# run as the user who runs the install, the way the Azure agent installs. Run as root (sudo), from
# the folder you want the agent in (it uses minzo-client-linux-amd64 next to this script, or
# downloads it from the server):
#   sudo ./install-agent.sh https://ci.internal.lan mz_... linux-pool [agent-name] [tags]
# tags, such as web,eu, are how a deployment to the pool picks this agent; pass "" as the agent name
# to keep the host name. Running this again replaces them, so pass them again.
# For a second agent on the same machine, put this script in another folder and run it there with a
# different pool or --name; each folder is its own agent, with its own service <product>.<pool>.<name>.
# The binary is installed as <product>-client, product being the server's branding (minzo unbranded),
# and the agent names its service after it.
# Pass the token as "-" to read it from stdin instead, so it is not in the process arguments or the
# sudo log (echo "$MZ_TOKEN" | sudo ./install-agent.sh https://ci.internal.lan - linux-pool).
# build-agents.sh builds the files to import under Agent binaries > Versions.
# Needs bash; git 2.31 or later for jobs that check out code; python on PATH for PythonRun@1; docker for
# container jobs.
set -euo pipefail
url="${1-}"
token="${2-}"
pool="${3-}"
name="${4-}"
tags="${5-}"

# Interactive fallback: with a required value missing on a terminal, prompt for it; with no
# terminal (cloud-init/user-data) fail as before, so an unattended install never hangs on a prompt.
if { [ -z "$url" ] || [ -z "$token" ] || [ -z "$pool" ]; } && [ ! -t 0 ]; then
	echo "usage: $0 <server url> <registration token> <pool> [agent name] [tags]" >&2
	exit 2
fi
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
[ "$token" = - ] && IFS= read -r token   # read the token from stdin: keep it out of argv and sudo logs
if [ -z "$url" ] || [ -z "$token" ] || [ -z "$pool" ]; then
	[ -n "$url" ]  || read -rp "Server URL: " url
	[ -n "$pool" ] || read -rp "Pool: " pool
	[ "$#" -ge 4 ] || read -rp "Agent name [$(hostname)]: " name
	[ "$#" -ge 5 ] || read -rp "Tags, separated by commas (optional): " tags
	[ -n "$token" ] || { read -rsp "Registration token: " token; echo; }   # hidden, never on the command line
fi
url="${url%/}"
name="${name:-$(hostname)}"
{ [ -n "$url" ] && [ -n "$token" ] && [ -n "$pool" ]; } || { echo "server url, registration token and pool are required" >&2; exit 2; }
# The script downloads the program it runs as root, so it talks to the server over https only, before
# any request (the agent refuses http too). curl also refuses a redirect to anything but https.
case "$url" in
https://?*) ;;
*) echo "the server url must start with https:// (got: $url)" >&2; exit 2 ;;
esac
fetch() { curl -fsSL --proto '=https' --proto-redir '=https' "$@"; }

# The agent folder is this script's own folder, and it belongs to the user who ran sudo (root if the
# script is run as root directly), the way the Azure agent's folder belongs to its installer.
install_dir="$(cd "$(dirname "$0")" && pwd)"
run_user="${SUDO_USER:-root}"

command -v git >/dev/null || echo "note: git is not installed; only jobs that check out code need it" >&2

# The server's product name (GET /api/org/identity), the same rule the agent reads back from its file
# name; minzo when the server is older or cannot be reached.
product="$(fetch -H "X-Requested-With: minzo" "$url/api/org/identity" 2>/dev/null | sed -n 's/.*"product":"\([a-z][a-z0-9-]*\)".*/\1/p' || true)"
exe="$install_dir/${product:-minzo}-client"
# A folder that already holds an agent keeps its name, so running this again updates that install
# instead of adding a second, differently named agent and service beside it.
for f in "$install_dir"/*-client; do
	[ -f "$f" ] && { exe="$f"; break; }
done

# A folder installed under another product name (the server was rebranded since): remove that agent's
# service and file first, so the folder never runs two agents on one key.
for old in "$install_dir"/*-client; do
	{ [ -f "$old" ] && [ "$old" != "$exe" ]; } || continue
	MZ_AGENT_CONFIG_DIR="$install_dir" "$old" service uninstall || true
	rm -f "$old"
done

# next to this script, as the Linux package has it
bin="$install_dir/minzo-client-linux-amd64"
[ -f "$bin" ] || bin=""
if [ -n "$bin" ] && [ "$bin" != "$exe" ]; then
	install -m 0755 "$bin" "$exe"
elif [ -z "$bin" ]; then
	# to a new file that then takes the name: Linux refuses to write over a program that runs, and a bad
	# download must not cost the agent that is there. The download waits in a folder only root can
	# write, since the agent folder belongs to the user whose jobs could plant a link there; install
	# removes the old name first, so a link at $exe is replaced, not followed.
	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
	fetch "$url/download/minzo-client" -o "$tmp/client"
	expected="$(fetch "$url/download/minzo-client.sha256" | awk '{print $1}')"
	actual="$(sha256sum "$tmp/client" | awk '{print $1}')"
	[ "$actual" = "$expected" ] || { echo "agent download checksum mismatch" >&2; exit 1; }
	install -m 0755 "$tmp/client" "$exe"
fi

# MZ_AGENT_CONFIG_DIR puts agent.json, agent.key and .env in the agent folder, not /etc/<product>, which is
# what makes the install self-contained and selects the per-agent service. Configure runs as the install
# user so the files are theirs; MINZO_TOKEN keeps the token out of configure's argv.
sudo -u "$run_user" env MZ_AGENT_CONFIG_DIR="$install_dir" MINZO_TOKEN="$token" \
	"$exe" configure --url "$url" --pool "$pool" --name "$name" --work "$install_dir/_work" ${tags:+--tags "$tags"}

# service install runs as root (it writes /etc/systemd/system) and, on this self-contained path, writes
# a unit that runs as $run_user and gives them the folder. It reads the folder from MZ_AGENT_CONFIG_DIR
# and the user from SUDO_USER.
MZ_AGENT_CONFIG_DIR="$install_dir" "$exe" service install

# The whole folder is the agent's, so a verified self-update can replace the binary in place.
chown -R "$run_user:" "$install_dir"   # their login group: not every user has a group of the same name

# The service is named for the product, pool and agent (ADR 0066), so a second agent in another folder
# has its own service; the agent says the name, so it is built in one place.
svc="$(MZ_AGENT_CONFIG_DIR="$install_dir" "$exe" service name)"
systemctl enable "$svc"
systemctl restart "$svc"   # not enable --now: an agent that already runs must load the new file and key
sleep 3                    # a service that cannot start needs a moment to fail; status then ends this script with an error
systemctl --no-pager status "$svc"
