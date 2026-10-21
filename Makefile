# SPDX-License-Identifier: Apache-2.0
#
# The targets assume Go is on PATH. On a host without Go, run them through Docker:
#   scripts/dev.sh make test

VERSION ?= dev
LDFLAGS := -X github.com/batikair/pipelines/internal/version.Version=$(VERSION)
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2

.PHONY: build test lint cross web

build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

test:
	go test ./...

lint:
	go vet ./...
	go run $(STATICCHECK) ./...

cross:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/ci-agent-linux-amd64 ./cmd/ci-agent
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/ci-agent-windows-amd64.exe ./cmd/ci-agent

web:
	@echo "The web UI arrives in milestone M14."
