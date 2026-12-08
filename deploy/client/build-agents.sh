#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Builds the agent binaries minzo-client-linux-amd64 and minzo-client-windows-amd64.exe, their
# .sha256 and .version files and the Linux package minzo-client-linux-amd64.tar.gz into the dist/
# subfolder (wiped and recreated each run), plus versioned copies (…-<VERSION>) of each binary, the
# package and the two install scripts, for a GitHub release and for the dashboard upload.
# The Windows one carries its version details (cmd/minzo-client/versioninfo.rc.in) and, when
# cmd/minzo-client/minzo.ico exists, its icon. Run it in the golang:1.27 image from this folder:
#   docker run --rm -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
# VERSION (default 1.0.1) is stamped into both, for example -e VERSION=1.0.2; its leading numbers
# make the Windows file version.
# The Windows binary embeds MinGit (git-for-windows), so a Windows agent runs checkout with no
# separate Git for Windows install. This script downloads MinGit, checks its sha256, and builds the
# Windows binary with -tags mingit; the Linux binary embeds nothing (docs/agents.md "Externals").
set -eu
cd "$(dirname "$0")"
VERSION="${VERSION:-1.0.1}"
case "$VERSION" in '' | *[!0-9A-Za-z.+-]*)
	echo "VERSION must be letters, digits, '.', '+' and '-'" >&2
	exit 2
	;;
esac
# All build output goes into dist/, so the client folder itself stays clean. src keeps the paths of
# the committed scripts and the systemd unit, which stay where they are.
src="$PWD"
out="$PWD/dist"
rm -rf "$out"
mkdir -p "$out"
if ! command -v x86_64-w64-mingw32-windres >/dev/null; then
	export DEBIAN_FRONTEND=noninteractive
	apt-get update -qq && apt-get install -y -qq --no-install-recommends binutils-mingw-w64-x86-64 >/dev/null
fi

dir="$PWD/cmd/minzo-client"
syso="$dir/rsrc_windows_amd64.syso"
rc="$(mktemp)"
mingit="$PWD/internal/agent/mingit.zip" # embedded into the Windows build by //go:embed
trap 'rm -f "$syso" "$rc" "$mingit"' EXIT

# MinGit (git-for-windows), embedded into the Windows binary so an agent needs no Git install. Pin
# both the version and the sha256; keep MINGIT_VERSION equal to gitBundleVersion in
# internal/agent/mingit.go, and update the NOTICE git-for-windows source tag together with them.
MINGIT_VERSION=2.56.1
MINGIT_SHA256=4a92850b6e917da4fd010669b614b55dccf5b0ec333a534cc4be4700dfefdafd
MINGIT_URL="https://github.com/git-for-windows/git/releases/download/v${MINGIT_VERSION}.windows.1/MinGit-${MINGIT_VERSION}-64-bit.zip"
if ! command -v curl >/dev/null; then
	apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates >/dev/null
fi
echo "downloading MinGit $MINGIT_VERSION..."
curl -fsSL "$MINGIT_URL" -o "$mingit"
echo "$MINGIT_SHA256  $mingit" | sha256sum -c - >/dev/null || { echo "MinGit sha256 mismatch" >&2; exit 1; }
# 1.2.3-rc1 gives 1,2,3,0; a version with no leading number, such as dev, gives 0,0,0,0.
set -- $(echo "${VERSION%%[!0-9.]*}" | tr . ' ') 0 0 0 0
icon=""
[ -f "$dir/minzo.ico" ] && icon="1 ICON \"$dir/minzo.ico\""
sed -e "s|@VERSION@|$VERSION|g" -e "s|@FILEVERSION@|$1,$2,$3,$4|g" -e "s|@ICON@|$icon|" \
	"$dir/versioninfo.rc.in" >"$rc"
# windres preprocesses with the image's cpp, as no mingw gcc is installed. Go links a .syso in the
# package folder into the builds its name allows: windows/amd64 only.
x86_64-w64-mingw32-windres --preprocessor=cpp -O coff -i "$rc" -o "$syso"

ldflags="-s -w -X minzo.dev/minzo/internal/version.Version=$VERSION"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$ldflags" -o "$out/minzo-client-linux-amd64" ./cmd/minzo-client
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags mingit -trimpath -ldflags "$ldflags" -o "$out/minzo-client-windows-amd64.exe" ./cmd/minzo-client
test "$("$out/minzo-client-linux-amd64" version)" = "minzo-client $VERSION"
x86_64-w64-mingw32-objdump -x "$out/minzo-client-windows-amd64.exe" | grep -q '\.rsrc'
strings -el "$out/minzo-client-windows-amd64.exe" | grep -q 'Minzo Dev'
# The rest of the files are made inside dist/, so run from there and keep the sidecar contents as
# bare names; the committed scripts and the unit come from the client folder ($src).
cd "$out"
# Sidecars for the server's agents/ folder: the checksum, and the version the server offers
# agents as an update (docs/agents.md, ADR 0034).
for f in minzo-client-linux-amd64 minzo-client-windows-amd64.exe; do
	sha256sum "$f" >"$f.sha256"
	echo "$VERSION" >"$f.version"
done
# The Linux package: the binary, its systemd unit and the install script, in one folder.
pkg="$(mktemp -d)/minzo-client"
mkdir -p "$pkg"
cp minzo-client-linux-amd64 "$src/install-agent.sh" "$pkg/"
cp "$src/minzo.service" "$pkg/"
tar -czf minzo-client-linux-amd64.tar.gz -C "$(dirname "$pkg")" minzo-client
rm -rf "$(dirname "$pkg")"
# Versioned copies carrying the version in the name, for a GitHub release and for the dashboard
# upload (docs/agents.md). The server parses the version out of these names and serves each file
# under both its versioned and its unversioned name.
cp minzo-client-linux-amd64 "minzo-client-linux-amd64-$VERSION"
cp minzo-client-windows-amd64.exe "minzo-client-windows-amd64-$VERSION.exe"
cp minzo-client-linux-amd64.tar.gz "minzo-client-linux-amd64-$VERSION.tar.gz"
cp "$src/install-agent.sh" "install-agent-$VERSION.sh"
cp "$src/install-agent.ps1" "install-agent-$VERSION.ps1"
echo "built version $VERSION into dist/:"
echo "  unversioned (server image agents/ folder): minzo-client-linux-amd64, minzo-client-windows-amd64.exe, minzo-client-linux-amd64.tar.gz"
echo "  versioned (GitHub release / dashboard upload): minzo-client-linux-amd64-$VERSION, minzo-client-windows-amd64-$VERSION.exe, minzo-client-linux-amd64-$VERSION.tar.gz, install-agent-$VERSION.sh, install-agent-$VERSION.ps1"
