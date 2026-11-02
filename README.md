<img src="docs/assets/logo.svg" width="64" alt="">

# AgentHall

> Status: v1 is implemented (milestones M1-M15). Features marked post-v1 are designed but not built.

This page explains what the platform is, why it exists, how to use it, and where
every design document lives. Start here if you are evaluating, building or contributing to it.

The product name is **AgentHall**. The binaries are `agenthall-server`, `agenthall-client` and
`agenthall-migrate`, and the Go module remains
`github.com/batikair/pipelines`.

## What it is

The platform is a self-hosted CI/CD engine, published under Apache-2.0. It has two parts:

| Part | What it does |
|---|---|
| `agenthall-server` (Go) | Receives git webhooks, compiles YAML pipelines, enforces access control and approval gates, schedules work, stores state in PostgreSQL and artifacts in S3-compatible storage. Serves the web UI. |
| `agenthall-client` (Go) | Runs on build machines and deployment targets (Linux and Windows; macOS too, not yet run on a real Mac). Pulls jobs from the server over outbound HTTPS, runs the steps, streams logs back. |
| `agenthall-migrate` (Go, separate module) | One-time converter for existing pipeline YAML. See [docs/migration/README.md](docs/migration/README.md). |

Pipelines use the stage / job / step / deployment YAML style that many teams already know: the
same keywords, the template system, the expression syntax and the deployment strategies. The
platform implements that language independently under its own vendor-neutral names. See
[docs/TRADEMARKS.md](docs/TRADEMARKS.md).

## Why

| Problem | How the platform addresses it |
|---|---|
| Deploy tools that push into servers need stored SSH keys or WinRM passwords. | Agents **pull** work over outbound HTTPS. Targets open no inbound ports, and the server stores no credentials for them. ([ADR 0001](docs/adr/0001-pull-model-long-poll.md)) |
| Pipeline logic copied into every app repo drifts. | App repos stay thin and `extends` a central template repo through `resources.repositories`, pinned to a tag or SHA. Scripts (`.ps1`/`.sh`) live in git. |
| A YAML edit can remove a production gate. | Approvals, branch control, required templates and locks are configured on the **environment**, never in YAML. ([ADR 0004](docs/adr/0004-checks-on-environments.md)) |
| Fleet deploys break everything at once. | `rolling` deployments with `maxParallel` as a count or a percentage. Rolling halts on the first failed batch and runs the `on.failure` rollback hook. |
| Rebuilding to roll back gives a different binary. | Artifacts are immutable. A redeploy of a historic run never builds or checks out app source; it deploys the stored package. ([ADR 0005](docs/adr/0005-redeploy-guard-plan-rewrite.md)) |

## Features

- **Pull agents with auto-registration.** An agent boots from cloud-init or PowerShell user-data,
  registers with a pre-shared registration token, joins a named pool, and can join an
  environment as a `virtualMachine` resource with tags. See [docs/agents.md](docs/agents.md).
- **Pipelines as code.** Full YAML language: stages, jobs, deployment jobs, templates with typed
  parameters, `extends`, `${{ }}` / `$[ ]` / `$(x)` expressions, matrix and parallel jobs,
  output variables. See [docs/yaml-reference.md](docs/yaml-reference.md) and
  [docs/expressions.md](docs/expressions.md).
- **Deployment strategies.** `runOnce` (all targets at once) and `rolling` with
  `maxParallel: N` or `"x%"`, lifecycle hooks (`preDeploy`, `deploy`, `routeTraffic`,
  `postRouteTraffic`, `on.failure`, `on.success`). See
  [docs/deployment-strategies.md](docs/deployment-strategies.md).
- **Production gate.** An approval check holds the stage in **Pending Approval** until a Release
  Manager or Admin approves it from the run page. Self-approval is blocked by default. See
  [docs/environments-and-approvals.md](docs/environments-and-approvals.md).
- **RBAC.** Roles that admins define from a fixed permission catalogue, each grant scoped to all items
  or to the user's own, held globally or per project. See
  [docs/rbac.md](docs/rbac.md).
- **Immutable artifacts and redeploy.** Artifacts go to S3-compatible storage through presigned
  URLs; the database row is insert-only. Redeploy runs are flagged `isRedeploy`. See
  [docs/artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md).
- **Git hosts.** GitHub, GitLab, `ms-git-repos` and generic git, chosen per service connection.
  Git credentials stay on the server; agents fetch through a job-token proxy.
- **Container jobs** on Linux agents (built after v1): `container`, `services`,
  `resources.containers`, step `target`. See [docs/agents.md](docs/agents.md#container-jobs).
- **Native task catalogue** (all versions start at `@1`): the 20 Tier 1 tasks run in v1. A plugin
  SDK for Node, PowerShell and native processes is built after v1. See
  [docs/tasks/README.md](docs/tasks/README.md) and [docs/plugin-sdk.md](docs/plugin-sdk.md).
- **Safety.** Heartbeat watchdog fails stale jobs, secrets are masked on the agent and again on
  the server, and `on.failure` hooks roll back. See [docs/security.md](docs/security.md).

## 5-minute quick start

The steps below use the web UI; every step has an API equivalent ([docs/api/rest.md](docs/api/rest.md)).

**1. Start the server stack** (PostgreSQL, S3-compatible storage, `agenthall-server`):

The stack needs a TLS certificate for `localhost` in `deploy/server/tls/server.crt` and
`deploy/server/tls/server.key` (the folder is gitignored):

```sh
git clone https://github.com/batikair/pipelines.git
cd pipelines/deploy/server
mkdir -p tls   # then copy server.crt and server.key into it
./setup.sh https://localhost:8443   # writes .env with random secrets and starts the stack
```

**2. Note the admin password.** `setup.sh` creates the first admin, `admin`, and prints its
one-time password.

Sign in at `https://localhost:8443` (the default `CI_LISTEN` is `:8443`).

**3. Create a registration token.** In the UI, open **Tokens**, create a token with
**Auto-create** and the new pool `linux-docker-builds`, and copy it. The token (`rt_…`) is shown once. The API
equivalent is `POST /api/regtokens` (see [docs/api/rest.md](docs/api/rest.md)).

**4. Register an agent** on a Linux machine with git 2.31 or later. The machine must trust the
server's certificate (add it to the system trust store if it is self-signed):

```sh
sudo curl -fsSL https://localhost:8443/download/agenthall-client-linux-amd64 -o /usr/local/bin/agenthall-client
sudo chmod 0755 /usr/local/bin/agenthall-client
sudo agenthall-client configure --url https://localhost:8443 --token rt_xxx --pool linux-docker-builds --name dev-01
sudo agenthall-client run     # foreground; use "agenthall-client service install" for a service
```

The agent appears as **online** under **Pools and agents** within one heartbeat (10 s).

> The agent refuses `http://` URLs unless configured with `--insecure-dev`, which is for local
> development only.

**5. Add a pipeline.**

1. Under **Projects**, create a project, and select it.
2. Under **Connections**, add a git connection (`github`, `gitlab`, `ms-git-repos` or
   `generic-git`) with its credentials and webhook secret.
3. Under **Pipelines**, create a pipeline that points at your repo. The YAML path defaults to
   `pipeline.yml`.
4. On the git host, add the webhook URL `https://<public-url>/api/hooks/<connectionId>` with the
   same secret.

**6. Push.** Commit this file as `pipeline.yml` (it is
[examples/hello-world/pipeline.yml](examples/hello-world/pipeline.yml)):

```yaml
trigger: [ main ]

pool: linux-docker-builds

steps:
  - checkout: self
  - script: echo "Hello from $(Agent.Name) building $(Build.SourceBranchName) @ $(Build.SourceVersion)"
    displayName: Say hello
```

```sh
git add pipeline.yml && git commit -m "Add pipeline" && git push
```

The push fires the webhook, the server compiles the pipeline, and the agent claims the job.
Watch the live log on the run page.

Next steps: a production deployment with a rolling strategy and an approval gate is in
[examples/dotnet-iis-app/](examples/dotnet-iis-app/pipeline.yml) and
[examples/templates-repo/](examples/templates-repo/). Environment checks are described in
[docs/environments-and-approvals.md](docs/environments-and-approvals.md).

## Repository layout

The server and the agent are two Go modules that share the module path
`github.com/batikair/pipelines`. Each test sits next to the code it checks.

```
LICENSE  NOTICE  README.md
deploy/server/        the server module and its install folder
  cmd/agenthall-server/   serve | migrate | bootstrap-admin | audit verify | version
  internal/pipeline/      schema, template, expr, plan, cron
  internal/protocol/      agent <-> server DTOs (versioned "v1"), also in deploy/client
  internal/mask/          secret masker, also in deploy/client
  internal/httptask/      HttpRequest@1, also in deploy/client
  internal/lint/          brand-word, SPDX and licence lint tests
  internal/server/        api, auditchain, auth, checks, cli, compiler, config, cronrunner,
                          dispatcher, gitprovider, gitproxy, guide, leader, objects, rbac,
                          retention, runs, scheduler, secrets, servertasks, store, tasks, watchdog
  migrations/             SQL migrations (0001_init.sql ...)
  web/                    React SPA (Vite, Tailwind CSS), embedded in agenthall-server; e2e/ holds
                          the browser tests
  test/e2e/               end-to-end scenario on real containers (run.sh)
  scripts/                dev.sh, testdb.sh, web.sh, combined.sh
  Dockerfile  docker-compose.yml  setup.sh  agents/ (agent binaries)
deploy/client/        the agent module and its install folder
  cmd/agenthall-client/   configure | run | service install/uninstall | version
  internal/agent/         config, registration, heartbeat, poll, capabilities, service,
                          executor (workspace, tasks, logging commands, git)
  sdk/                    plugin task SDKs (Node, PowerShell), embedded in agenthall-client
  build-agents.sh  install-agent.sh/.ps1  cloud-init.yaml  user-data.ps1  agenthall.service
examples/             example pipelines, templates, scripts and a plugin
docs/                 documentation (index below)
tools/migrate/        agenthall-migrate, a separate Go module
```

Component-level detail is in [docs/architecture.md](docs/architecture.md).

## Development

Every command runs in Docker, so the host needs only Docker and, on Windows, Git Bash.
`scripts/dev.sh` runs one command in the `golang:1.27` image. It copies the module folder, plus the
repository's `docs/` and `examples/`, into the container and copies back the files the command
writes, so it works even when Docker cannot mount the repository's drive.

Each module's own tests:

```sh
cd deploy/server && scripts/dev.sh go test ./...
cd deploy/client && scripts/dev.sh go test ./...
```

The server's database and object-store tests need PostgreSQL 16 and an S3-compatible store. Start
disposable ones first; they keep their data in memory, so nothing is written to the host:

```sh
deploy/server/scripts/testdb.sh start
cd deploy/server && scripts/dev.sh go test ./...
deploy/server/scripts/testdb.sh stop
```

While they run, `scripts/dev.sh` connects the toolchain container to them and makes a missing
database a test failure. Without them, those tests are skipped with a message.

Some tests need the server and the agent together. They carry the build tag `integration` and run
in a tree that `scripts/combined.sh` joins from both modules in `bin/combined/`:

```sh
cd deploy/server
scripts/combined.sh scripts/dev.sh go test -tags integration ./internal/...
```

The server image builds from its folder with `docker build -t agenthall-server:local deploy/server`.
The Dockerfile builds the web UI in a Node stage first, so the image always carries it.

The web UI's JavaScript steps run in pinned Docker images through `scripts/web.sh`, so Node is
never needed on the host and `node_modules` never exists in the working tree. Run them from
`deploy/server`:

```sh
scripts/web.sh lock                                     # regenerate web/package-lock.json
scripts/web.sh build                                    # install, run the self-checks, build web/dist
scripts/combined.sh scripts/web.sh e2e                  # the browser tests
scripts/combined.sh scripts/web.sh e2e flows/smoke.spec.js  # one spec
```

A plain Go build needs no Node step: without a built bundle, the server serves a placeholder page.
Browser test reports, traces and screenshots land in `bin/combined/bin/web-e2e/`.

The end-to-end scenario of [docs/roadmap.md](docs/roadmap.md#end-to-end-scenario) runs on real
containers: the server image, PostgreSQL, the object store, a local git host and three agents.
It needs only bash and Docker, and removes what it created when it exits:

```sh
cd deploy/server && scripts/combined.sh test/e2e/run.sh
```

`agenthall-migrate` is a separate Go module in `tools/migrate/`, so `make` does not build or test it.
Its tests read `docs/migration/`, and `go generate` there rewrites `tasks_gen.go` from those
tables. On a host without Go, run the same commands in `golang:1.27` with the repository mounted:

```sh
cd tools/migrate && go test ./... && go build -o agenthall-migrate .
docker run --rm -v "$PWD:/w" -w /w/tools/migrate golang:1.27 go test ./...   # from the repository root
```

## Documentation

**Design**

| Document | Contents |
|---|---|
| [docs/architecture.md](docs/architecture.md) | Requirements, components, end-to-end flow, storage, trade-offs, scale and failure modes |
| [docs/flowcharts.md](docs/flowcharts.md), [docs/flowcharts-detailed.md](docs/flowcharts-detailed.md) | Flowcharts as Mermaid diagrams with PNG copies: an overview, and detailed ones drawn from the code ([PNG index](docs/diagrams/README.md)) |
| [docs/adr/](docs/adr/) | Architecture decision records: [0001 pull model](docs/adr/0001-pull-model-long-poll.md), [0002 git proxy](docs/adr/0002-git-creds-job-token-proxy.md), [0003 presigned URLs](docs/adr/0003-presigned-object-storage-urls.md), [0004 checks on environments](docs/adr/0004-checks-on-environments.md), [0005 redeploy guard](docs/adr/0005-redeploy-guard-plan-rewrite.md), [0006 scheduler leader](docs/adr/0006-scheduler-leader-skip-locked.md), [0007 task catalogue](docs/adr/0007-native-task-catalogue-plugin-sdk.md), [0008 shorthands](docs/adr/0008-shorthands-compile-to-tasks.md), [0009 git host status](docs/adr/0009-report-run-status-to-git-hosts.md), [0010 trigger polling](docs/adr/0010-poll-git-hosts-for-triggers.md), [0011 Plan format](docs/adr/0011-plan-format.md), [0012 sessions, tokens and route permissions](docs/adr/0012-sessions-tokens-and-route-permissions.md), [0013 agent registration, claims and liveness](docs/adr/0013-agent-registration-claims-and-liveness.md), [0014 git mirrors, proxy and trigger queue](docs/adr/0014-git-mirrors-proxy-and-trigger-queue.md), [0015 scheduler, deployments and status outbox](docs/adr/0015-scheduler-reconcile-deployments-and-status-outbox.md), and 0016 to 0023 in the folder |
| [docs/security.md](docs/security.md) | Threat model, secrets, masking, transport |
| [docs/roadmap.md](docs/roadmap.md) | Phase A, milestones M1–M15, post-v1 items, open items |
| [docs/tech-debt.md](docs/tech-debt.md) | Deliberate shortcuts and their remediation plan |

**Pipeline authors**

| Document | Contents |
|---|---|
| [docs/yaml-reference.md](docs/yaml-reference.md) | Every YAML key |
| [docs/expressions.md](docs/expressions.md) | `${{ }}`, `$[ ]`, `$(x)`, functions, coercion |
| [docs/variables.md](docs/variables.md) | Predefined variables and environment mapping |
| [docs/logging-commands.md](docs/logging-commands.md) | `##ci[...]` commands and log formatting |
| [docs/deployment-strategies.md](docs/deployment-strategies.md) | `runOnce`, `rolling`, the halt rule, hooks |
| [docs/environments-and-approvals.md](docs/environments-and-approvals.md) | Checks, Pending Approval, locks |
| [docs/artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md) | Immutable artifacts, redeploy guard |
| [docs/tasks/README.md](docs/tasks/README.md) | Task catalogue and tiers, one page per task |
| [docs/migration/README.md](docs/migration/README.md) | Converting existing pipeline YAML with `agenthall-migrate` |

**Operators and integrators**

| Document | Contents |
|---|---|
| [docs/agents.md](docs/agents.md) | Pools, environments, auto-registration, install, heartbeat |
| [docs/rbac.md](docs/rbac.md) | Roles and permissions |
| [docs/configuration.md](docs/configuration.md) | Server environment variables, agent flags, file locations, TLS |
| [docs/git-hosts.md](docs/git-hosts.md) | Webhook and polling triggers, run status as a required check, host tokens, DMZ proxy |
| [docs/runbooks/](docs/runbooks/) | Operational runbooks |
| [docs/web-ui.md](docs/web-ui.md) | Web UI screens, the Dashboard, and the API each screen calls |
| [docs/api/rest.md](docs/api/rest.md) | REST API used by the UI and scripts |
| [docs/api/agent-protocol.md](docs/api/agent-protocol.md) | Agent ⇄ server protocol (`/api/agent/v1`) |
| [docs/plugin-sdk.md](docs/plugin-sdk.md) | Writing task plugins (`task.yaml`, Node and PowerShell SDKs; built after v1) |

**Examples**

| Path | Shows |
|---|---|
| [examples/hello-world/](examples/hello-world/pipeline.yml) | Smallest pipeline (`steps:` root) |
| [examples/dotnet-iis-app/](examples/dotnet-iis-app/pipeline.yml) | Thin app repo that `extends` a central template; .NET to an IIS fleet, rolling, production gate |
| [examples/templates-repo/](examples/templates-repo/) | Central template repo: `pipelines/`, `stages/`, `steps/`, `variables/`, `scripts/` |
| [examples/docker-api-app/](examples/docker-api-app/pipeline.yml) | Linux Docker fleet, stage templates, `runOnce` and percentage `rolling` |
| [examples/library-ci/](examples/library-ci/pipeline.yml) | Matrix, dependencies, output variables, conditions |
| [examples/nightly-db-maintenance/](examples/nightly-db-maintenance/pipeline.yml) | Agentless job, `ManualApproval@1`, schedules, pipeline resource trigger |
| [examples/plugins/webhook-notify/](examples/plugins/webhook-notify/) | Plugin task bundle |
| [examples/environment-checks/](examples/environment-checks/production.json) | A production environment's check list |
| [deploy/client/](deploy/client/) | Agent build and bootstrap: `build-agents.sh`, `cloud-init.yaml`, `user-data.ps1`, `agenthall.service` |

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). Product names used for
interoperability belong to their owners; see [docs/TRADEMARKS.md](docs/TRADEMARKS.md).

## Contributing

v1 is done; the post-v1 items are in [docs/roadmap.md](docs/roadmap.md). Comments on the design
are welcome as issues. Before you send code:

- Follow the naming rules in [docs/TRADEMARKS.md](docs/TRADEMARKS.md). The brand lint test
  enforces them.
- Put an SPDX header (`SPDX-License-Identifier: Apache-2.0`) on every source file.
- Use only dependencies under Apache-2.0, MIT, BSD or ISC licenses.
- Record every deliberate shortcut (a `shortcut:` code comment) in
  [docs/tech-debt.md](docs/tech-debt.md).
