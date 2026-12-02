# SPDX-License-Identifier: Apache-2.0
#
# minzo-server image. Build from this folder (the folder is the whole build context):
#   docker build -f Dockerfile --build-arg VERSION=1.2.3 -t minzo-server:local .
# To install on a host without the source: build here, `docker save minzo-server:local -o
# minzo-server-image.tar`, and copy the tar next to setup.sh (it loads it).
# The binaries are static and the server runs as a non-root user. TLS files are mounted at run
# time, never copied in (docker-compose.yml mounts ./tls). The agent binaries for GET /download/
# come from agents/ (minzo-client-linux-amd64 and minzo-client-windows-amd64.exe, built by
# build-agents.sh in the client repository; they are not committed) and are in
# /usr/share/minzo/agents (MZ_AGENT_DIR), with minzo-client-linux-amd64.tar.gz, install-agent.sh and
# install-agent.ps1 when those are in agents/ too (the Downloads page lists what is there). Refresh them
# there, then rebuild the image.

# The web UI bundle, built on the same Node tag as the web UI build: npm ci, then npm run build.
FROM node:24.21.0-trixie-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ ./
RUN npm run build

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG VERSION=1.0.0
RUN CGO_ENABLED=0 go build -trimpath \
	-ldflags "-s -w -X minzo.dev/minzo/internal/version.Version=${VERSION}" \
	-o /out/minzo-server ./cmd/minzo-server

# The same Debian release and git as the golang:1.27 build and test image. The server runs git
# for its mirrors in /var/lib/minzo/git (MZ_GIT_CACHE_DIR), owned by the server user so a fresh
# volume there is writable; /var/lib/minzo/backups (MZ_BACKUP_DIR) likewise, 0700, for local backup
# destinations (ADR 0050). Their parent is MZ_STATE_DIR and is owned by the server user too, so an
# install with no administrator can leave the setup token there (ADR 0062). postgresql-client (17 in
# trixie; it dumps and restores PostgreSQL 16) gives the database backups pg_dump, pg_restore and
# psql (ADR 0047).
FROM debian:trixie-slim
RUN apt-get update && \
	apt-get install -y --no-install-recommends git ca-certificates postgresql-client && \
	rm -rf /var/lib/apt/lists/* && \
	install -d -o 65532 -g 65532 /var/lib/minzo /var/lib/minzo/git && 	install -d -o 65532 -g 65532 -m 0700 /var/lib/minzo/backups
COPY --from=build /out/minzo-server /minzo-server
COPY agents/ /usr/share/minzo/agents/
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/minzo-server"]
CMD ["serve"]
