#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Starts or stops the disposable PostgreSQL that the database tests use:
#   scripts/testdb.sh start    # then: scripts/dev.sh make test
#   scripts/testdb.sh stop
#
# The data lives on tmpfs inside the container, so nothing is written to the host and every start
# is empty. While the container runs, scripts/dev.sh joins its network and sets
# CI_TEST_DATABASE_URL and CI_REQUIRE_DB=1 for the command it runs.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /var/lib

name=pipelines-testdb
network=pipelines-dev
image="${CI_TESTDB_IMAGE:-postgres:16-alpine}"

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
	# TCP, not the socket: during initdb the entrypoint runs a socket-only server and restarts it.
	for _ in $(seq 1 60); do
		if docker exec "$name" pg_isready -h 127.0.0.1 -U ci -d ci >/dev/null 2>&1; then
			exit 0
		fi
		sleep 1
	done
	echo "testdb: $name did not become ready" >&2
	exit 1
	;;
stop)
	docker rm -f "$name" >/dev/null 2>&1 || true
	;;
*)
	echo "usage: scripts/testdb.sh start|stop" >&2
	exit 2
	;;
esac
