#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Builds the agent binaries Agenthall-linux-amd64 and Agenthall-windows-amd64.exe into this folder.
# The Windows one carries its version details (cmd/Agenthall/versioninfo.rc.in) and, when
# cmd/Agenthall/agenthall.ico exists, its icon. Run it in the golang:1.27 image from this folder:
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

dir="$PWD/cmd/Agenthall"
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
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$ldflags" -o Agenthall-linux-amd64 ./cmd/Agenthall
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$ldflags" -o Agenthall-windows-amd64.exe ./cmd/Agenthall
test "$(./Agenthall-linux-amd64 version)" = "Agenthall $VERSION"
x86_64-w64-mingw32-objdump -x Agenthall-windows-amd64.exe | grep -q '\.rsrc'
strings -el Agenthall-windows-amd64.exe | grep -q 'AgentHall'
sha256sum Agenthall-linux-amd64 >Agenthall-linux-amd64.sha256
sha256sum Agenthall-windows-amd64.exe >Agenthall-windows-amd64.exe.sha256
echo "built Agenthall-linux-amd64 and Agenthall-windows-amd64.exe, version $VERSION"
