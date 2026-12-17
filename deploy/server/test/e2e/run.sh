#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Runs the end-to-end scenario of docs/roadmap.md on real containers (ADR 0023):
#   test/e2e/run.sh
#
# It builds the server image, starts PostgreSQL 16 and SeaweedFS on tmpfs, the git host and the
# server on network pipelines-e2e, bootstraps the admin and runs TestScenario through
# scripts/dev.sh as container pipelines-e2e-driver, which creates the three agents through the
# Docker socket. It exits 0 on a pass and otherwise names the step that failed. Scratch files and,
# after a failure, every container's log land in bin/e2e/. The host needs only bash and Docker.
#
# Docker safety (KTD2): every container and the network it creates carry the label
# pipelines-e2e=1, and it removes only what that label lists. It records every other container
# first and fails if one of them was removed or stopped by the time it is done.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /githost

# pwd -W gives Git Bash's D:/... form, which the Docker CLI on Windows needs for build and cp.
root="$(cd "$(dirname "$0")/../.." && { pwd -W 2>/dev/null || pwd; })"
out="$root/bin/e2e"
net=pipelines-e2e
label=pipelines-e2e=1
image=pipelines-e2e-server:local
driver=pipelines-e2e-driver
dbURL='postgres://ci:ci@db:5432/ci?sslmode=disable'
step=setup
started=$SECONDS

# snapshot prints "id name status" of every container without the label. It leaves out
# containers started with --rm: those of another session remove themselves whenever they end.
snapshot() {
	local ids
	ids="$(docker ps -aq)"
	[ -n "$ids" ] || return 0
	# shellcheck disable=SC2086
	{ docker inspect -f '{{.Id}} {{.Name}} {{.State.Status}} {{.HostConfig.AutoRemove}} {{index .Config.Labels "pipelines-e2e"}}' $ids 2>/dev/null || true; } |
		awk '$4 == "false" && $5 != "1" { print $1, $2, $3 }'
}

# sweep removes the containers and the network that carry the label, and nothing else.
sweep() {
	local ids
	ids="$(docker ps -aq --filter "label=$label")"
	# shellcheck disable=SC2086
	[ -z "$ids" ] || docker rm -f $ids >/dev/null
	ids="$(docker network ls -q --filter "label=$label")"
	# shellcheck disable=SC2086
	[ -z "$ids" ] || docker network rm $ids >/dev/null
}

teardown() {
	local rc=$? c now id name status
	set +e
	if [ "$rc" -ne 0 ]; then
		for c in $(docker ps -a --filter "label=$label" --format '{{.Names}}'); do
			docker logs "$c" >"$out/$c.log" 2>&1
		done
	fi
	[ "$(docker inspect -f '{{index .Config.Labels "pipelines-e2e"}}' "$driver" 2>/dev/null)" != 1 ] ||
		docker rm -f "$driver" >/dev/null
	sweep
	docker image rm "$image" >/dev/null 2>&1
	while read -r id name status; do
		[ -n "$id" ] || continue
		now="$(docker inspect -f '{{.State.Status}}' "$id" 2>/dev/null)"
		if [ -z "$now" ] || { [ "$status" = running ] && [ "$now" != running ]; }; then
			echo "e2e: SAFETY: ${name#/} was removed or stopped" >&2
			rc=1
		fi
	done <<<"$before"
	if [ "$rc" -eq 0 ]; then
		echo "e2e: PASS in $((SECONDS - started)) s" >&2
	else
		echo "e2e: FAILED at step $step after $((SECONDS - started)) s; logs in $out" >&2
	fi
	exit "$rc"
}

# wait_for runs its command once a second until it succeeds, for up to 60 tries.
wait_for() {
	local what="$1"
	shift
	for _ in $(seq 1 60); do
		"$@" >/dev/null 2>&1 && return 0
		sleep 1
	done
	echo "e2e: $what did not become ready" >&2
	return 1
}

before="$(snapshot)"
trap teardown EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
sweep
rm -rf "$out" && mkdir -p "$out/githost"

echo "e2e: building $image and the git host" >&2
docker build -f "$root/deploy/server.Dockerfile" --build-arg VERSION=e2e -t "$image" "$root" >"$out/build.log" 2>&1 ||
	{ tail -n 30 "$out/build.log" >&2; exit 1; }
"$root/scripts/dev.sh" sh -c 'mkdir -p bin/e2e/githost && CGO_ENABLED=0 go build -o bin/e2e/githost/githost ./test/e2e/githost'
cp "$root/test/e2e/githost/start.sh" "$out/githost/"

echo "e2e: starting the stack" >&2
docker network create --label "$label" "$net" >/dev/null
docker run -d --name pipelines-e2e-db --label "$label" --network "$net" --network-alias db \
	--tmpfs /var/lib/postgresql/data -e POSTGRES_USER=ci -e POSTGRES_PASSWORD=ci -e POSTGRES_DB=ci \
	postgres:16-alpine -c fsync=off >/dev/null
docker run -d --name pipelines-e2e-s3 --label "$label" --network "$net" --network-alias s3 --tmpfs /data \
	-e AWS_ACCESS_KEY_ID=e2e -e AWS_SECRET_ACCESS_KEY=e2e-secret-key \
	chrislusf/seaweedfs:3.97 server -s3 -dir=/data >/dev/null
docker create --name pipelines-e2e-githost --label "$label" --network "$net" --network-alias githost \
	golang:1.27.5 sh /githost/start.sh >/dev/null
docker cp "$out/githost" pipelines-e2e-githost:/githost
docker start pipelines-e2e-githost >/dev/null
# TCP, not the socket: during initdb the entrypoint runs a socket-only server and restarts it.
wait_for "pipelines-e2e-db" docker exec pipelines-e2e-db pg_isready -h 127.0.0.1 -U ci -d ci
wait_for "pipelines-e2e-s3" docker exec pipelines-e2e-s3 wget -q -O /dev/null http://127.0.0.1:8333/healthz
wait_for "the bucket" sh -c 'echo "s3.bucket.create -name ci-e2e" | docker exec -i pipelines-e2e-s3 weed shell -master=127.0.0.1:9333 &&
	echo s3.bucket.list | docker exec -i pipelines-e2e-s3 weed shell -master=127.0.0.1:9333 | grep -q ci-e2e'
wait_for "pipelines-e2e-githost" docker exec pipelines-e2e-githost curl -sf -o /dev/null http://127.0.0.1/ca.pem
docker exec pipelines-e2e-githost curl -sf http://127.0.0.1/ca.pem >"$out/ca.pem"

# The server's mirrors run Debian git, which trusts only the system bundle (ADR 0023).
docker create --name pipelines-e2e-server --label "$label" --network "$net" --network-alias server \
	-e MZ_DATABASE_URL="$dbURL" -e MZ_LISTEN=:8080 -e MZ_PUBLIC_URL=http://server:8080 \
	-e MZ_MASTER_KEY="$(head -c 32 /dev/urandom | base64)" -e MZ_HEARTBEAT_TIMEOUT=25s \
	-e MZ_S3_ENDPOINT=http://s3:8333 -e MZ_S3_BUCKET=ci-e2e \
	-e AWS_ACCESS_KEY_ID=e2e -e AWS_SECRET_ACCESS_KEY=e2e-secret-key "$image" >/dev/null
docker cp pipelines-e2e-server:/etc/ssl/certs/ca-certificates.crt "$out/ca-bundle.crt"
cat "$out/ca.pem" >>"$out/ca-bundle.crt"
docker cp "$out/ca-bundle.crt" pipelines-e2e-server:/etc/ssl/certs/ca-certificates.crt
docker start pipelines-e2e-server >/dev/null
wait_for "pipelines-e2e-server" sh -c \
	'[ "$(docker exec pipelines-e2e-githost curl -s -o /dev/null -w "%{http_code}" http://server:8080/api/me)" = 401 ]'
docker exec pipelines-e2e-server /ci-server bootstrap-admin --username admin | tr -d '\r\n' >"$out/admin-password"

echo "e2e: running the scenario" >&2
step=scenario
rc=0
MZ_DEV_ARGS="--name $driver --label $label --network $net -v /var/run/docker.sock:/var/run/docker.sock
	-e MZ_E2E=1 -e MZ_E2E_ADMIN_PASSWORD=$(cat "$out/admin-password") -e MZ_E2E_IMAGE=$image
	-e MZ_E2E_SERVER=http://server:8080 -e MZ_E2E_DATABASE_URL=$dbURL" \
	"$root/scripts/dev.sh" go test ./test/e2e/ -run '^TestScenario$' -count=1 -v -timeout 15m 2>&1 |
	tee "$out/driver.log" || rc=$?
if [ "$rc" -ne 0 ]; then
	failed="$(grep -m1 -o -- '--- FAIL: TestScenario/[^ ]*' "$out/driver.log" || true)"
	step="${failed#--- FAIL: TestScenario/}"
	step="${step:-scenario}"
fi
exit "$rc"
