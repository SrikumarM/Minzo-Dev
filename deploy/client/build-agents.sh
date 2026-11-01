#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Builds the agent binaries agenthall-client-linux-amd64 and agenthall-client-windows-amd64.exe, their
# .sha256 and .version files and the Linux package agenthall-client-linux-amd64.tar.gz into this folder.
# The Windows one carries its version details (cmd/agenthall-client/versioninfo.rc.in) and, when
# cmd/agenthall-client/agenthall.ico exists, its icon. Run it in the golang:1.27 image from this folder:
#   docker run --rm -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
# VERSION (default 1.0.0) is stamped into both, for example -e VERSION=1.0.1; its leading numbers
# make the Windows file version.
set -eu
cd "$(dirname "$0")"
VERSION="${VERSION:-1.0.0}"
case "$VERSION" in '' | *[!0-9A-Za-z.+-]*)
	echo "VERSION must be letters, digits, '.', '+' and '-'" >&2
	exit 2
	;;
esac
if ! command -v x86_64-w64-mingw32-windres >/dev/null; then
	export DEBIAN_FRONTEND=noninteractive
	apt-get update -qq && apt-get install -y -qq --no-install-recommends binutils-mingw-w64-x86-64 >/dev/null
fi

dir="$PWD/cmd/agenthall-client"
syso="$dir/rsrc_windows_amd64.syso"
rc="$(mktemp)"
trap 'rm -f "$syso" "$rc"' EXIT
# 1.2.3-rc1 gives 1,2,3,0; a version with no leading number, such as dev, gives 0,0,0,0.
set -- $(echo "${VERSION%%[!0-9.]*}" | tr . ' ') 0 0 0 0
icon=""
[ -f "$dir/agenthall.ico" ] && icon="1 ICON \"$dir/agenthall.ico\""
sed -e "s|@VERSION@|$VERSION|g" -e "s|@FILEVERSION@|$1,$2,$3,$4|g" -e "s|@ICON@|$icon|" \
	"$dir/versioninfo.rc.in" >"$rc"
# windres preprocesses with the image's cpp, as no mingw gcc is installed. Go links a .syso in the
# package folder into the builds its name allows: windows/amd64 only.
x86_64-w64-mingw32-windres --preprocessor=cpp -O coff -i "$rc" -o "$syso"

ldflags="-s -w -X github.com/batikair/pipelines/internal/version.Version=$VERSION"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$ldflags" -o agenthall-client-linux-amd64 ./cmd/agenthall-client
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$ldflags" -o agenthall-client-windows-amd64.exe ./cmd/agenthall-client
test "$(./agenthall-client-linux-amd64 version)" = "agenthall-client $VERSION"
x86_64-w64-mingw32-objdump -x agenthall-client-windows-amd64.exe | grep -q '\.rsrc'
strings -el agenthall-client-windows-amd64.exe | grep -q 'AgentHall'
# Sidecars for the server's agents/ folder: the checksum, and the version the server offers
# agents as an update (docs/agents.md, ADR 0034).
for f in agenthall-client-linux-amd64 agenthall-client-windows-amd64.exe; do
	sha256sum "$f" >"$f.sha256"
	echo "$VERSION" >"$f.version"
done
# The Linux package: the binary, its systemd unit and the install script, in one folder.
pkg="$(mktemp -d)/agenthall-client"
mkdir -p "$pkg"
cp agenthall-client-linux-amd64 install-agent.sh "$pkg/"
cp agenthall.service "$pkg/"
tar -czf agenthall-client-linux-amd64.tar.gz -C "$(dirname "$pkg")" agenthall-client
rm -rf "$(dirname "$pkg")"
echo "built agenthall-client-linux-amd64, agenthall-client-windows-amd64.exe and agenthall-client-linux-amd64.tar.gz, version $VERSION"
