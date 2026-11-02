#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Runs one command in a tree that joins the server and the agent, for the tests that need both
# halves (build tag integration) and for the end-to-end runs. The tree is rebuilt each time in
# bin/combined at the repository root (gitignored) from deploy/server and deploy/client:
#   deploy/server/scripts/combined.sh scripts/dev.sh go test -tags integration ./...
#   deploy/server/scripts/combined.sh scripts/web.sh e2e
#   deploy/server/scripts/combined.sh test/e2e/run.sh
# Each module's own tests run without it: scripts/dev.sh go test ./... in deploy/server or
# deploy/client.
set -euo pipefail

if [ "$#" -eq 0 ]; then
	echo "usage: deploy/server/scripts/combined.sh <command> [args...]" >&2
	exit 2
fi

server="$(cd "$(dirname "$0")/.." && pwd)"
client="$server/../client"
tree="$server/../../bin/combined"

rm -rf "$tree" && mkdir -p "$tree"
tar -C "$server" --exclude=./.env --exclude=./agents --exclude=./tls --exclude=./bin \
	--exclude=./web/node_modules -cf - . | tar -C "$tree" -xf -
cp -r "$client/internal/agent" "$client/internal/gittest" "$client/internal/objectstest" "$tree/internal/"
cp -r "$client/cmd/." "$tree/cmd/"
cp -r "$client/sdk" "$tree/sdk" # the agent embeds the plugin task SDKs
cp "$client/agenthall.service" "$tree/" # read by internal/agent/service/service_test.go
cp -r "$server/../../examples" "$tree/examples"
cp -r "$server/../../docs/." "$tree/docs/" # the tests check the full docs/, a superset of the copies here
cp "$server/docs/embed.go" "$tree/docs/" # the server's own list of Guide pages

cd "$tree"
exec "$@"
