#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Runs one command inside the Go toolchain image, for hosts without Go:
#   scripts/dev.sh make test
#
# The working tree (without .git/ and bin/) is streamed into the container with tar instead of a
# bind mount, because Docker Desktop may not share the drive the repository is on. Files the
# command creates or changes are streamed back. Module and build caches live in named volumes.
# shortcut: a file the command deletes stays on the host, and symlinks and empty directories are
# not copied back, switch to a bind mount once every developer host can share the repository
# drive (TD-32).
#
# MZ_DEV_ARGS adds docker run arguments, split on spaces; scripts/web.sh e2e names the container
# and passes MZ_WEB_E2E=1 with it:
#   MZ_DEV_ARGS='--name pipelines-webe2e -e MZ_WEB_E2E=1' scripts/dev.sh go test ./internal/server/cli/
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /src

if [ "$#" -eq 0 ]; then
	echo "usage: scripts/dev.sh <command> [args...]" >&2
	exit 2
fi

image="${MZ_DEV_IMAGE:-golang:1.27.5}"
root="$(cd "$(dirname "$0")/.." && pwd)"

# While scripts/testdb.sh has the test database and store running, join their network so the
# database and object-store tests run, and fail rather than skip if they cannot reach them. A
# MZ_DEV_ARGS that names its own --network (test/e2e/run.sh) keeps the command off theirs.
running() {
	[[ "${MZ_DEV_ARGS:-}" != *--network* ]] && [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]
}
db=()
if running pipelines-testdb; then
	db=(--network pipelines-dev
		-e "MZ_TEST_DATABASE_URL=postgres://ci:ci@pipelines-testdb:5432/ci?sslmode=disable"
		-e MZ_REQUIRE_DB=1)
fi
if running pipelines-tests3; then
	[ "${#db[@]}" -gt 0 ] || db=(--network pipelines-dev)
	db+=(-e MZ_TEST_S3_ENDPOINT=http://pipelines-tests3:8333
		-e AWS_ACCESS_KEY_ID=citest -e AWS_SECRET_ACCESS_KEY=citestsecret
		-e AWS_EC2_METADATA_DISABLED=true
		-e MZ_REQUIRE_S3=1)
fi

# In deploy/server or deploy/client the repository's docs/ and examples/ are two folders up; the
# tests that check the docs and every example read them from the module root, so they are streamed
# in there. The repository docs/ is a superset of deploy/server/docs, whose files are copies.
extra=()
if [ ! -d "$root/examples" ] && [ -d "$root/../../examples" ]; then
	extra=(-C "$root/../.." examples docs)
fi
# Inside the container the command's stdout goes to stderr, so stdout carries only the tar
# stream of changed files.
tar -C "$root" --anchored --exclude=./.git --exclude=./bin --exclude=docs/embed.go -cf - . ${extra[@]+"${extra[@]}"} |
	docker run --rm -i \
		-v pipelines-gomod:/go/pkg/mod \
		-v pipelines-gocache:/root/.cache/go-build \
		${db[@]+"${db[@]}"} \
		${MZ_DEV_ARGS:-} \
		"$image" sh -c '
			mkdir -p /src && tar -xf - -C /src && touch /tmp/.start && cd /src || exit 125
			"$@" 1>&2
			rc=$?
			# ctime, not mtime: a command can set an old mtime, but not an old ctime.
			find . -cnewer /tmp/.start -type f -print0 | tar --null -T - -cf - || [ "$rc" -ne 0 ] || rc=125
			exit $rc' sh "$@" |
	tar -xf - -C "$root"
