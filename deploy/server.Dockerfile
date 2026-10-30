# SPDX-License-Identifier: Apache-2.0
#
# Agenthall-server image. Build from the repository root:
#   docker build -f deploy/server.Dockerfile --build-arg VERSION=1.2.3 -t agenthall-server:local .
# The binaries are static and the server runs as a non-root user. TLS files are mounted at run
# time, never copied in (deploy/docker-compose.yml mounts deploy/tls). The agent binaries for
# GET /download/ are in /usr/share/ci/agents (CI_AGENT_DIR).

# The web UI bundle, built on the same Node tag as scripts/web.sh with the same steps.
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
	-ldflags "-s -w -X github.com/batikair/pipelines/internal/version.Version=${VERSION}" \
	-o /out/Agenthall-server ./cmd/Agenthall-server
# The agent binaries, served under /download/ from CI_AGENT_DIR.
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
	-ldflags "-s -w -X github.com/batikair/pipelines/internal/version.Version=${VERSION}" \
	-o /out/agents/Agenthall-linux-amd64 ./cmd/Agenthall && \
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
	-ldflags "-s -w -X github.com/batikair/pipelines/internal/version.Version=${VERSION}" \
	-o /out/agents/Agenthall-windows-amd64.exe ./cmd/Agenthall

# The same Debian release and git as the golang:1.27 build and test image. The server runs git
# for its mirrors in /var/lib/ci/git (CI_GIT_CACHE_DIR), owned by the server user so a fresh
# volume there is writable.
FROM debian:trixie-slim
RUN apt-get update && \
	apt-get install -y --no-install-recommends git ca-certificates && \
	rm -rf /var/lib/apt/lists/* && \
	install -d -o 65532 -g 65532 /var/lib/ci/git
COPY --from=build /out/Agenthall-server /Agenthall-server
COPY --from=build /out/agents/ /usr/share/ci/agents/
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/Agenthall-server"]
CMD ["serve"]
