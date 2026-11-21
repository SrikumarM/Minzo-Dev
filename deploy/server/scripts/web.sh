#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Runs the web UI's JavaScript steps in a pinned Node image, never with host Node:
#   scripts/web.sh lock    regenerates web/package-lock.json from web/package.json
#   scripts/web.sh build   installs from the lockfile, runs the self-checks, builds web/dist with
#                          Vite and Tailwind CSS, then checks the output (web/dist.test.mjs: no
#                          inline script or style, one script, one stylesheet, no data: URI)
#   scripts/web.sh e2e [playwright test arguments]
#                          builds web/dist, starts TestWebHarness (scripts/dev.sh) in the
#                          background as pipelines-webe2e on the test database and store, and runs
#                          the browser flows in the Playwright image of the @playwright/test pin, in
#                          the harness's network namespace; reports, traces and screenshots land in
#                          bin/web-e2e/. Example: scripts/web.sh e2e flows/smoke.spec.js
#
# web/ is streamed into the container with tar, without node_modules/ and dist/, and only the
# lockfile, dist/ or the flows' output is streamed back, so node_modules never exists in the
# working tree. No cache volume is mounted. deploy/server.Dockerfile uses the same Node image tag.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /web

image=node:24.21.0-trixie-slim
web="$(cd "$(dirname "$0")/../web" && pwd)"

# run streams web/ into the image, runs the shell command $1 there and tars the path $2 back.
run() {
	tar -C "$web" --exclude=./node_modules --exclude=./dist -cf - . |
		docker run --rm -i "$image" sh -c '
			mkdir -p /web && tar -xf - -C /web && cd /web || exit 125
			sh -c "$1" 1>&2 && tar -cf - "$2"' sh "$1" "$2" |
		tar -xf - -C "$web"
}

case "${1:-}" in
lock) run "npm install --package-lock-only --ignore-scripts" package-lock.json ;;
build)
	find "$web/dist" -mindepth 1 ! -name .gitkeep -delete
	run "npm ci --ignore-scripts && npm run build" dist
	;;
e2e)
	shift
	root="$(cd "$web/.." && pwd)"
	out="$root/bin/web-e2e"
	harness=pipelines-webe2e
	pw="$(sed -n 's/.*"@playwright\/test": *"\([0-9.]*\)".*/\1/p' "$web/package.json")"
	rm -rf "$out" && mkdir -p "$out"
	"$root/scripts/testdb.sh" start
	"$0" build
	docker rm -f "$harness" >/dev/null 2>&1 || true
	trap 'docker rm -f "$harness" >/dev/null 2>&1 || true' EXIT
	MZ_DEV_ARGS="--name $harness -e MZ_WEB_E2E=1" "$root/scripts/dev.sh" go test -tags integration ./internal/server/cli/ \
		-run '^TestWebHarness$' -count=1 -v -timeout 30m >"$out/harness.log" 2>&1 &
	harnessPID=$!
	# /seed answers once the seeded runs are in place; curl fails until the container is up.
	until docker exec "$harness" curl -sf --max-time 600 -o /dev/null http://127.0.0.1:9000/seed 2>/dev/null; do
		kill -0 "$harnessPID" 2>/dev/null || { echo "web e2e: the harness stopped, see $out/harness.log" >&2; exit 1; }
		sleep 2
	done
	rc=0
	tar -C "$web" --exclude=./node_modules --exclude=./dist -cf - . |
		docker run --rm -i --network "container:$harness" "mcr.microsoft.com/playwright:v$pw-noble" sh -c '
			mkdir -p /web && tar -xf - -C /web && cd /web || exit 125
			npm ci --ignore-scripts 1>&2 && npx playwright test -c e2e/playwright.config.mjs "$@" 1>&2
			rc=$?
			mkdir -p e2e/out && tar -cf - -C e2e/out .
			exit $rc' sh "$@" |
		tar -xf - -C "$out" || rc=$?
	docker exec "$harness" curl -sf -X POST http://127.0.0.1:9000/done >/dev/null || true
	wait "$harnessPID" || rc=$?
	echo "web e2e: traces, report and screenshots in $out; the server's test log in $out/harness.log" >&2
	exit "$rc"
	;;
*)
	echo "usage: scripts/web.sh lock|build|e2e [playwright test arguments]" >&2
	exit 2
	;;
esac
