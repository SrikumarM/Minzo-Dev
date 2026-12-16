#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# One-time server setup on a host with Docker (run it in Git Bash on Windows):
#   ./setup.sh https://ci.internal.lan:8443
# It writes .env with random secrets (kept if it exists), starts PostgreSQL and minzo-server, and
# prints the first-run setup token, which /signup turns into the first admin. Put TLS files in ./tls first (server.crt,
# server.key), or pass --no-tls to run plain HTTP behind a reverse proxy.
# The bucket comes from the environment (see .env.template): MZ_S3_ENDPOINT, MZ_S3_PUBLIC_ENDPOINT,
# MZ_S3_BUCKET, MZ_S3_REGION, MZ_S3_ACCESS_KEY, MZ_S3_SECRET. AWS S3 with an instance role needs only
# MZ_S3_BUCKET and MZ_S3_REGION. For the built-in store, set MZ_S3_ENDPOINT=http://objects:8333 and
# setup.sh adds the local-s3 profile for you:
#   MZ_S3_ENDPOINT=http://objects:8333 MZ_S3_PUBLIC_ENDPOINT=http://ci.internal.lan:8333 \
#   MZ_S3_ACCESS_KEY=ci ./setup.sh https://ci.internal.lan:8443
# For an external database, set MZ_DATABASE_URL and setup.sh leaves the local-db profile out:
#   MZ_DATABASE_URL='postgres://user:pass@db.host:5432/ci?sslmode=require' ./setup.sh https://ci.internal.lan:8443
# To run a second stack on the same host (a test, say), pass its own Compose project name and
# on-prem object-store port; the server port comes from the URL:
#   ./setup.sh http://localhost:18443 --no-tls --project ci-test --s3-port 18333
# COMPOSE_PROJECT_NAME and MZ_S3_PORT in the environment do the same.
set -euo pipefail
cd "$(dirname "$0")"

url=""
tls=1
s3port="${MZ_S3_PORT:-8333}"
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
		cert=/etc/minzo/tls/server.crt
		key=/etc/minzo/tls/server.key
	else
		cert=
		key=
	fi
	scheme=http
	[ "$tls" = 1 ] && scheme=https
	umask 077
	pgpass=$(openssl rand -hex 16)
	# Database: built-in (profile local-db) unless MZ_DATABASE_URL in the environment names an external one.
	dburl="${MZ_DATABASE_URL:-}"
	profiles=""
	if [ -z "$dburl" ]; then
		profiles="local-db"
		dburl="postgres://ci:$pgpass@postgres:5432/ci?sslmode=disable"
	fi
	# Object store: built-in (profile local-s3) only when the endpoint points at the in-stack service;
	# it has no keys of its own, so give it a random secret.
	s3secret=
	if [ "${MZ_S3_ENDPOINT:-}" = http://objects:8333 ]; then
		profiles="${profiles:+$profiles,}local-s3"
		s3secret=$(openssl rand -hex 20)
	fi
	cat >.env <<ENV
# Which built-in services run: local-db (PostgreSQL), local-s3 (SeaweedFS), both, or neither.
COMPOSE_PROFILES=$profiles
MZ_PUBLIC_URL=$url
MZ_PORT=$port
MZ_S3_PORT=$s3port
MZ_DATABASE_URL=$dburl
MZ_S3_ENDPOINT=${MZ_S3_ENDPOINT:-}
MZ_S3_PUBLIC_ENDPOINT=${MZ_S3_PUBLIC_ENDPOINT:-${MZ_S3_ENDPOINT:-}}
MZ_S3_BUCKET=${MZ_S3_BUCKET:-minzo-artifacts}
MZ_S3_REGION=${MZ_S3_REGION:-us-east-1}
MZ_S3_ACCESS_KEY=${MZ_S3_ACCESS_KEY:-}
MZ_TLS_CERT=$cert
MZ_TLS_KEY=$key
MZ_TRUSTED_PROXIES=${MZ_TRUSTED_PROXIES:-}
POSTGRES_PASSWORD=$pgpass
MZ_S3_SECRET=${MZ_S3_SECRET:-$s3secret}
MZ_MASTER_KEY=$(openssl rand -base64 32)
ENV
	[ -z "${COMPOSE_PROJECT_NAME:-}" ] || echo "COMPOSE_PROJECT_NAME=$COMPOSE_PROJECT_NAME" >>.env
	echo "wrote .env (back it up: MZ_MASTER_KEY decrypts every stored secret); scheme $scheme, profiles [${profiles:-none}]"
fi

if [ -f minzo-server-image.tar ]; then
	docker load -i minzo-server-image.tar
	grep -q '^MZ_SERVER_IMAGE=' .env || echo 'MZ_SERVER_IMAGE=minzo-server:local' >>.env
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

# exec, not run: only the hash is in the database, so the token the server just logged can be read
# only from the file inside the running server container, as the user that owns it.
echo "the first-run setup token (open /signup with it to create the first admin):"
docker compose exec -T server /minzo-server setup-token
