# SPDX-License-Identifier: Apache-2.0
#
# The targets assume Go is on PATH. On a host without Go, run them through Docker:
#   scripts/dev.sh make test
# `make web` runs on the host itself: it builds the web UI in Docker (scripts/web.sh).

VERSION ?= dev
LDFLAGS := -X github.com/batikair/pipelines/internal/version.Version=$(VERSION)
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2

.PHONY: build test lint web

build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

test:
	@[ -n "$$CI_TEST_DATABASE_URL" ] || echo "NOTE: CI_TEST_DATABASE_URL is not set, so the database tests, including the RBAC matrix, are SKIPPED. Run scripts/testdb.sh start first." >&2
	go test ./...

lint:
	go vet ./...
	go run $(STATICCHECK) ./...

web:
	scripts/web.sh build
