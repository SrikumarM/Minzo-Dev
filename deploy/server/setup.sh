#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# One-time server setup on a host with Docker (run it in Git Bash on Windows):
#   ./setup.sh https://ci.internal.lan:8443
# It writes .env with random secrets (kept if it exists), starts PostgreSQL and minzo-server, and
# prints the one-time password of the first admin. Put TLS files in ./tls first (server.crt,
# server.key), or pass --no-tls to run plain HTTP behind a reverse proxy.
# The bucket comes from the environment (see .env.template): CI_S3_ENDPOINT, CI_S3_PUBLIC_ENDPOINT,
# CI_S3_BUCKET, CI_S3_REGION, CI_S3_ACCESS_KEY, CI_S3_SECRET. AWS S3 with an instance role needs only
# CI_S3_BUCKET and CI_S3_REGION. For the on-prem store, uncomment the ON-PREM ONLY blocks in
# docker-compose.yml first, then:
#   CI_S3_ENDPOINT=http://objects:8333 CI_S3_PUBLIC_ENDPOINT=http://ci.internal.lan:8333 \
#   CI_S3_ACCESS_KEY=ci ./setup.sh https://ci.internal.lan:8443
# To run a second stack on the same host (a test, say), pass its own Compose project name and
# on-prem object-store port; the server port comes from the URL:
#   ./setup.sh http://localhost:18443 --no-tls --project ci-test --s3-port 18333
# COMPOSE_PROJECT_NAME and CI_S3_PORT in the environment do the same.
set -euo pipefail
cd "$(dirname "$0")"

url=""
tls=1
s3port="${CI_S3_PORT:-8333}"
while [ "$#" -gt 0 ]; do
	case "$1" in
	--no-tls) tls=0 ;;
	--project) [ "$#" -ge 2 ] || { echo "--project needs a name" >&2; exit 2; }; export COMPOSE_PROJECT_NAME="$2"; shift ;;
	--s3-port) [ "$#" -ge 2 ] || { echo "--s3-port needs a port" >&2; exit 2; }; s3port="$2"; shift ;;
	-*) echo "unknown option $1" >&2; exit 2 ;;
	*) url="$1" ;;
	esac
	shift
done
case "$s3port" in '' | *[!0-9]*) echo "the object-store port must be a number" >&2; exit 2 ;; esac

if [ ! -f .env ]; then
	[ -n "$url" ] || { echo "usage: ./setup.sh <public url, e.g. https://ci.internal.lan:8443> [--no-tls] [--project name] [--s3-port port]" >&2; exit 2; }
	url="${url%/}"
	host="${url#*://}"
	host="${host%%/*}"
	host="${host%%:*}"
	port="${url##*:}"
	case "$port" in '' | *[!0-9]* | */*) port=8443 ;; esac
	if [ "$tls" = 1 ]; then
		[ -f tls/server.crt ] && [ -f tls/server.key ] || { echo "put server.crt and server.key in ./tls, or pass --no-tls" >&2; exit 1; }
		cert=/etc/ci/tls/server.crt
		key=/etc/ci/tls/server.key
	else
		cert=
		key=
	fi
	scheme=http
	[ "$tls" = 1 ] && scheme=https
	umask 077
	# the on-prem store has no keys of its own, so give it a random secret
	s3secret=
	[ "${CI_S3_ENDPOINT:-}" != http://objects:8333 ] || s3secret=$(openssl rand -hex 20)
	cat >.env <<ENV
CI_PUBLIC_URL=$url
CI_PORT=$port
CI_S3_PORT=$s3port
CI_S3_ENDPOINT=${CI_S3_ENDPOINT:-}
CI_S3_PUBLIC_ENDPOINT=${CI_S3_PUBLIC_ENDPOINT:-${CI_S3_ENDPOINT:-}}
CI_S3_BUCKET=${CI_S3_BUCKET:-ci-artifacts}
CI_S3_REGION=${CI_S3_REGION:-us-east-1}
CI_S3_ACCESS_KEY=${CI_S3_ACCESS_KEY:-}
CI_TLS_CERT=$cert
CI_TLS_KEY=$key
POSTGRES_PASSWORD=$(openssl rand -hex 16)
CI_S3_SECRET=${CI_S3_SECRET:-$s3secret}
CI_MASTER_KEY=$(openssl rand -base64 32)
ENV
	# kept in .env so a later docker compose command in this folder finds the same project and files
	[ "$tls" = 0 ] || printf 'COMPOSE_PATH_SEPARATOR=:
COMPOSE_FILE=docker-compose.yml:docker-compose.tls.yml
' >>.env
	[ -z "${COMPOSE_PROJECT_NAME:-}" ] || echo "COMPOSE_PROJECT_NAME=$COMPOSE_PROJECT_NAME" >>.env
	echo "wrote .env (back it up: CI_MASTER_KEY decrypts every stored secret); scheme $scheme"
fi

if [ -f minzo-server-image.tar ]; then
	docker load -i minzo-server-image.tar
	# An .env written before a rename names the old image: ci-server before AgentHall (ADR 0032),
	# agenthall-server before Minzo Dev. Left alone, compose keeps running the image .env names.
	sed -i.bak -E 's/^CI_SERVER_IMAGE=(ci|agenthall)-server:local$/CI_SERVER_IMAGE=minzo-server:local/' .env && rm -f .env.bak
	grep -q '^CI_SERVER_IMAGE=' .env || echo 'CI_SERVER_IMAGE=minzo-server:local' >>.env
	docker compose up -d
else
	docker compose up -d --build
fi

echo "waiting for the server..."
for _ in $(seq 1 60); do
	state=$(docker compose ps --format '{{.Service}} {{.State}}' server 2>/dev/null || true)
	case "$state" in *running*) break ;; esac
	sleep 2
done
sleep 5

echo "creating the first admin (the password is shown once):"
docker compose run --rm server bootstrap-admin --username admin
