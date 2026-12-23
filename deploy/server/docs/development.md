# Development

How the repository is laid out, how to build and test it, and how to build and release the agent.

## Repository layout

The server and the agent are two Go modules that share the module path `minzo.dev/minzo`. Each test
sits next to the code it checks.

```
LICENSE  NOTICE  README.md
deploy/server/        the server module and its install folder
  cmd/minzo-server/   serve | migrate | bootstrap-admin | setup-token | audit verify | seed-demo |
                      task import | backup keygen | restore | version
  internal/pipeline/      schema, template, expr, plan, cron
  internal/protocol/      agent <-> server DTOs (versioned "v1"), also in deploy/client
  internal/mask/          secret masker, also in deploy/client
  internal/httptask/      HttpRequest@1, also in deploy/client
  internal/lint/          brand-word, SPDX and licence lint tests
  internal/safedial/      outbound dialer that refuses loopback and link-local addresses
  internal/server/        api, auditchain, auth, backup, checks, cli, compiler, config, cronrunner,
                          demoseed, dispatcher, gitprovider, gitproxy, guide, leader, mcp, notify,
                          objects, plugins, rbac, retention, runs, scheduler, secrets, servertasks,
                          starters, store, tasks, watchdog
  migrations/             SQL migrations (0001_init.sql ...)
  web/                    React SPA (Vite, Tailwind CSS), embedded in minzo-server; e2e/ holds
                          the browser tests
  test/e2e/               end-to-end scenario on real containers (run.sh)
  scripts/                dev.sh, testdb.sh, web.sh, combined.sh
  docs/                   copy of docs/ that the in-app Guide serves
  Dockerfile  docker-compose.yml  .env.template  setup.sh  make-deploy-bundle.ps1
  agents/                 the two install scripts (copied here, not in git)
deploy/client/        the agent module and its install folder
  cmd/minzo-client/   configure | run | service <action> | version
  internal/agent/         config, registration, heartbeat, poll, capabilities, service,
                          executor (workspace, tasks, logging commands, git)
  sdk/                    plugin task SDKs (Node, PowerShell), embedded in minzo-client
  build-agents.sh  install-agent.sh/.ps1  cloud-init.yaml  user-data.ps1  minzo.service
examples/             example pipelines, templates, scripts and a plugin
docs/                 documentation (index below)
tools/migrate/        minzo-migrate, a separate Go module
```

Component-level detail is in [Architecture](architecture.md).

## Build and test

Every command runs in Docker, so the host needs only Docker and, on Windows, Git Bash.
`scripts/dev.sh` runs one command in the `golang:1.27.5` image. Each module's own tests:

```sh
cd deploy/server && scripts/dev.sh go test ./...
cd deploy/client && scripts/dev.sh go test ./...
```

The server's database and object-store tests need PostgreSQL 16 and an S3-compatible store; start
disposable ones first (they keep data in memory):

```sh
deploy/server/scripts/testdb.sh start
cd deploy/server && scripts/dev.sh go test ./...
deploy/server/scripts/testdb.sh stop
```

Integration tests (build tag `integration`) run in a tree `scripts/combined.sh` joins from both
modules; the web UI's JavaScript steps run in pinned Docker images through `scripts/web.sh`:

```sh
cd deploy/server
scripts/combined.sh scripts/dev.sh go test -tags integration ./internal/...
scripts/web.sh build                                    # install, self-checks, build web/dist
scripts/combined.sh scripts/web.sh e2e                  # browser tests
scripts/combined.sh test/e2e/run.sh                     # full end-to-end on real containers
```

The Guide shows the Mermaid charts of its pages as SVG files under `deploy/server/docs/charts/`,
drawn ahead because the web UI's CSP refuses the inline styles a chart drawn in the page needs.
After you change a chart, draw them again (the Playwright image, with a pinned mermaid); the guide
tests fail until you do:

```sh
cd deploy/server && scripts/charts.sh
```

The server image builds with `docker build -t minzo-server:local deploy/server` (the Dockerfile builds
the web UI first). `minzo-migrate` is a separate module in `tools/migrate/`:

```sh
cd tools/migrate && go test ./... && go build -o minzo-migrate .
```

## Build and release the agent

You build the agent and import it on the dashboard; the server image carries no agent binaries.

### 1. Build the binaries

Run `build-agents.sh` in the Go toolchain image from `deploy/client`. `VERSION` is stamped into the
binaries and every file name; it defaults to `1.0.1`. Bump it for every build: a version already
imported is refused (`409`), and agents only update to a newer one.

```sh
cd deploy/client
docker run --rm -e VERSION=1.0.3 -v "$PWD:/src" -w /src golang:1.27.5 sh build-agents.sh
```

On Windows Git Bash, stop the path mangling of `/src` and `-w` with `MSYS_NO_PATHCONV=1` and a
Windows-style volume path:

```sh
MSYS_NO_PATHCONV=1 docker run --rm -e VERSION=1.0.3 -v "$(pwd -W):/src" -w /src golang:1.27.5 sh build-agents.sh
```

The Windows binary embeds MinGit, so a Windows agent runs `checkout` with no separate Git install (the
build verifies MinGit's SHA-256 and needs outbound HTTPS). It writes only versioned files into
`deploy/client/dist/` (wiped and recreated each run, so the client folder itself stays clean):

| File | What it is |
|---|---|
| `minzo-client-linux-amd64-<VERSION>` | Linux x64 agent |
| `minzo-client-windows-amd64-<VERSION>.exe` | Windows x64 agent, MinGit embedded |
| `minzo-client-linux-amd64-<VERSION>.tar.gz` | Linux package: binary, `minzo.service`, `install-agent.sh` |
| `install-agent-<VERSION>.sh`, `install-agent-<VERSION>.ps1` | Install scripts |

### 2. Import on the dashboard

Open **Agent binaries > Versions** and drop in the files from `dist/` as they are. No server rebuild or
restart, and older versions stay for rollback. The `/download/` names then resolve to the version marked **Set as default** there, else the newest
version. Until the first import there is no agent to download, so import before installing agents.

`deploy/server/agents/` holds only `install-agent.sh` and `install-agent.ps1` (the fallback the image
serves at `/download/`). `make-deploy-bundle.ps1` keeps them in sync with `deploy/client`, copying a
script only when its SHA-256 differs, and the deploy bundle ships just those two in `agents/`.

See [agents.md](agents.md#building-and-publishing-agent-binaries).

## Contributing

Issues and pull requests are welcome. Before you send code:

- Follow the naming rules in [TRADEMARKS.md](TRADEMARKS.md). The brand lint test enforces
  them.
- Put an SPDX header (`SPDX-License-Identifier: Apache-2.0`) on every source file.
- Use only dependencies under Apache-2.0, MIT, BSD or ISC licenses.

## License

Apache License 2.0. See [LICENSE](../LICENSE) and [NOTICE](../NOTICE). Product names used for
interoperability belong to their owners; see [TRADEMARKS.md](TRADEMARKS.md).
