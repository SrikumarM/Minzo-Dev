#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Starts or stops the disposable PostgreSQL and S3-compatible store (SeaweedFS) the tests use:
#   scripts/testdb.sh start    # then: scripts/dev.sh make test
#   scripts/testdb.sh stop
#
# The data lives on tmpfs inside the containers, so nothing is written to the host and every start
# is empty. While they run, scripts/dev.sh joins their network and sets MZ_TEST_DATABASE_URL,
# MZ_REQUIRE_DB=1, MZ_TEST_S3_ENDPOINT and MZ_REQUIRE_S3=1 for the command it runs.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /var/lib

name=pipelines-testdb
s3=pipelines-tests3
network=pipelines-dev
image="${MZ_TESTDB_IMAGE:-postgres:16-alpine}"
s3image="${MZ_TESTS3_IMAGE:-chrislusf/seaweedfs:3.97}"

case "${1:-}" in
start)
	docker network inspect "$network" >/dev/null 2>&1 || docker network create "$network" >/dev/null
	if [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" != true ]; then
		docker rm -f "$name" >/dev/null 2>&1 || true
		# fsync off: the data is thrown away anyway, and the tests create many databases.
		docker run -d --name "$name" --network "$network" --tmpfs /var/lib/postgresql/data \
			-e POSTGRES_USER=ci -e POSTGRES_PASSWORD=ci -e POSTGRES_DB=ci \
			"$image" -c max_connections=300 -c fsync=off >/dev/null
	fi
	# SeaweedFS checks signatures only when an identity is configured; these keys are the identity.
	if [ "$(docker inspect -f '{{.State.Running}}' "$s3" 2>/dev/null)" != true ]; then
		docker rm -f "$s3" >/dev/null 2>&1 || true
		docker run -d --name "$s3" --network "$network" --tmpfs /data 			-e AWS_ACCESS_KEY_ID=citest -e AWS_SECRET_ACCESS_KEY=citestsecret 			"$s3image" server -s3 -dir=/data >/dev/null
	fi
	# TCP, not the socket: during initdb the entrypoint runs a socket-only server and restarts it.
	ready=
	for _ in $(seq 1 60); do
		if docker exec "$name" pg_isready -h 127.0.0.1 -U ci -d ci >/dev/null 2>&1; then
			ready=1
			break
		fi
		sleep 1
	done
	[ -n "$ready" ] || { echo "testdb: $name did not become ready" >&2; exit 1; }
	for _ in $(seq 1 60); do
		if docker exec "$s3" wget -q -O /dev/null http://127.0.0.1:8333/healthz >/dev/null 2>&1; then
			exit 0
		fi
		sleep 1
	done
	echo "testdb: $s3 did not become ready" >&2
	exit 1
	;;
stop)
	docker rm -f "$name" "$s3" >/dev/null 2>&1 || true
	;;
*)
	echo "usage: scripts/testdb.sh start|stop" >&2
	exit 2
	;;
esac
