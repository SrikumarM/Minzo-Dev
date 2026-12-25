#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Tests every plugin task under linux/, windows/ and common/, then builds each into dist/<name>-<version>.zip
# with task.yaml and bin/task (bin/task.exe for Windows, both for common) at the zip root, ready for
# `minzo-server task import`. Run it from anywhere: bash plugins/build.sh
# It builds in the golang:1.27.5 image. The folder is streamed in with tar, as scripts/dev.sh does,
# because Docker Desktop may not share the drive the repository is on.
# shortcut: x64 only; one process target cannot cover linux-arm64 too, add a per-platform target to the agent when arm64 agents need these tasks.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /src
cd "$(dirname "$0")"

if [ "${1:-}" != --in-container ]; then
	rm -rf dist
	mkdir dist
	# Inside the container the build log goes to stderr, so stdout carries only the tar of dist/.
	tar --exclude=./dist -cf - . | docker run --rm -i \
		-v pipelines-gomod:/go/pkg/mod -v pipelines-gocache:/root/.cache/go-build \
		"${MZ_DEV_IMAGE:-golang:1.27.5}" sh -c 'mkdir /src && tar -xf - -C /src && cd /src && bash build.sh --in-container >&2 && tar -C dist -cf - .' |
		tar -xf - -C dist
	ls -l dist
	exit 0
fi

go test ./...
go vet ./...
GOOS=windows go vet ./...
for d in common/*/; do # a common task's tests run on Linux above; this compiles them for Windows
	GOOS=windows go test -c -o /dev/null "./$d"
done
mkdir -p dist
go build -o /tmp/bundle ./tools/bundle
for yaml in linux/*/task.yaml windows/*/task.yaml common/*/task.yaml; do
	dir=$(dirname "$yaml")
	name=$(sed -n 's/^name: *//p' "$yaml")
	version=$(sed -n 's/^version: *//p' "$yaml")
	# A common task holds both binaries; its target bin/task runs as bin/task.exe on a Windows agent.
	case "$dir" in
	linux/*) builds="linux:bin/task" ;;
	windows/*) builds="windows:bin/task.exe" ;;
	*) builds="linux:bin/task windows:bin/task.exe" ;;
	esac
	files=()
	for b in $builds; do
		goos=${b%%:*} bin=${b#*:}
		CGO_ENABLED=0 GOOS=$goos GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "/tmp/out/$name/$bin" "./$dir"
		files+=("$bin=/tmp/out/$name/$bin")
	done
	/tmp/bundle "dist/$name-$version.zip" "task.yaml=$yaml" "${files[@]}"
	echo "built dist/$name-$version.zip"
done
