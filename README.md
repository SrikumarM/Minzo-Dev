# Self-hosted YAML pipeline platform

> Status: design specification (Phase A). Not implemented yet.

This page explains what the platform is, why it exists, how it is meant to be used, and where
every design document lives. Start here if you are evaluating, building or contributing to it.

Working name: the final product name is open item O1 (see [roadmap](docs/roadmap.md#open-items)).
Until then the binaries are `ci-server`, `ci-agent` and `ci-migrate`, and the Go module is
`github.com/batikair/pipelines`.

## What it is

The platform is a self-hosted CI/CD engine, published under Apache-2.0. It has two parts:

| Part | What it does |
|---|---|
| `ci-server` (Go) | Receives git webhooks, compiles YAML pipelines, enforces access control and approval gates, schedules work, stores state in PostgreSQL and artifacts in S3-compatible storage. Serves the web UI. |
| `ci-agent` (Go) | Runs on build machines and deployment targets (Linux and Windows). Pulls jobs from the server over outbound HTTPS, runs the steps, streams logs back. |
| `ci-migrate` (Go, separate module) | One-time converter for existing pipeline YAML. See [docs/migration/README.md](docs/migration/README.md). |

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
- **Container jobs** on Linux agents: `container`, `services`, `resources.containers`, step
  `target`.
- **Native task catalogue** (all versions start at `@1`) plus a plugin SDK for Node, PowerShell
  and native processes. See [docs/tasks/README.md](docs/tasks/README.md) and
  [docs/plugin-sdk.md](docs/plugin-sdk.md).
- **Safety.** Heartbeat watchdog fails stale jobs, secrets are masked on the agent and again on
  the server, and `on.failure` hooks roll back. See [docs/security.md](docs/security.md).

## 5-minute quick start (target UX)

> **This is the intended flow; M15 checks it end to end.** Since M14 the web UI serves every
> screen it uses, and the API covers the same flow: the
> server, `bootstrap-admin`, registration tokens (through the API) and agent registration work.
> Connections and pipelines can be created through the API, and webhooks, polling, schedules,
> pipeline triggers and the manual queue create runs with pinned commits
> ([docs/git-hosts.md](docs/git-hosts.md)). The scheduler carries each run through its stages,
> jobs and rolling deployments, runs `Wait@1` and `ManualApproval@1` server jobs, and reports the
> run's status to the git host. Environment checks (branch control, required template, approval,
> exclusive lock) gate each deployment stage, and approvals are decided through the API. Agents run the jobs: checkout and the script tasks (`CommandLine@1`, `BashScript@1`,
> `PowerShellScript@1`, `PythonRun@1`), with logs, step records and output variables read through
> the API. Jobs publish and download artifacts (`ArtifactPublish@1`, `ArtifactDownload@1`), and
> `POST /api/runs/{id}/redeploy` deploys an older run's artifacts again. Variable groups and
> secure files live in each project's library (`/api/variable-groups`, `/api/secure-files`); a
> job gets its secrets when its agent claims it, downloads secure files with
> `SecureFileDownload@1`, and the server masks every log line again before it stores it. M12
> added the other Tier 1 tasks, and M14 the web UI.

**1. Start the server stack** (PostgreSQL, S3-compatible storage, `ci-server`):

```sh
git clone https://github.com/batikair/pipelines.git
cd pipelines
docker compose -f deploy/docker-compose.yml up -d
```

**2. Create the first admin.** The command prints a one-time password.

```sh
docker compose -f deploy/docker-compose.yml exec server \
  ci-server bootstrap-admin --username admin
```

Sign in at `https://localhost:8443` (the default `CI_LISTEN` is `:8443`).

**3. Create a registration token.** In the UI, open **Registration tokens**, create a token
scoped to the pool `linux-docker-builds`, and copy it. The token (`rt_…`) is shown once. The API
equivalent is `POST /api/regtokens` (see [docs/api/rest.md](docs/api/rest.md)).

**4. Register an agent** on any Linux machine with Docker:

```sh
curl -fsSL https://localhost:8443/download/ci-agent-linux-amd64 -o /usr/local/bin/ci-agent
chmod 0755 /usr/local/bin/ci-agent
ci-agent configure --url https://localhost:8443 --token rt_xxx --pool linux-docker-builds --name dev-01
ci-agent run          # foreground; use "ci-agent service install" for a service
```

The agent appears as **online** under **Pools & agents** within one heartbeat (10 s).

> How the compose stack provides a TLS certificate for `localhost` is TBD (decided in M1). The
> agent refuses `http://` URLs unless started with `--insecure-dev`, which is for local
> development only.

**5. Add a pipeline.**

1. Under **Connections**, add a git connection (`github`, `gitlab`, `ms-git-repos` or
   `generic-git`) with its credentials and webhook secret.
2. Under **Pipelines**, create a pipeline that points at your repo. The YAML path defaults to
   `pipeline.yml`.
3. On the git host, add the webhook URL `https://<public-url>/api/hooks/<connectionId>` with the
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

The target layout. Milestones M1 to M9 are built: the Go module, `cmd/`, `internal/version/`, `internal/lint/`, `internal/pipeline/`, `internal/protocol/`, `internal/agent/` (registration, heartbeat, job poll, service install, and `executor`, which holds the masker and the `##ci` parser), `internal/server/` (`api`, `auth`, `cli`, `compiler`, `config`, `cronrunner`, `dispatcher`, `gitprovider`, `gitproxy`, `leader`, `objects`, `rbac`, `retention`, `runs`, `scheduler`, `secrets`, `servertasks`, `store`, `tasks`, `watchdog`), `migrations/`, `scripts/`, `docs/`, `examples/`, `deploy/` and, since M14, `web/` exist. The rest arrives milestone by milestone ([docs/roadmap.md](docs/roadmap.md)).

```
LICENSE  NOTICE  README.md  Makefile  go.mod
cmd/ci-server/        serve | migrate | bootstrap-admin | task import
cmd/ci-agent/         configure | run | service install/uninstall | version
internal/pipeline/    shared by server and agent: schema, template, expr, plan, cron
internal/protocol/    agent <-> server DTOs (versioned "v1")
internal/mask/        secret masker
internal/lint/        brand-word lint test
internal/server/      db, auth, rbac, api, gitprovider, gitproxy, compiler, scheduler,
                      checks, dispatcher, watchdog, artifacts, secrets, tasks,
                      servertasks, externals, cronrunner, web
internal/agent/       config, register, heartbeat, poll, capabilities, workspace,
                      executor, tasks, container, logcmd, git
sdk/node/             task SDK for Node plugins
sdk/powershell/       task SDK for PowerShell plugins
migrations/           SQL migrations (0001_init.sql ...)
web/                  React SPA (JavaScript and JSX, built with esbuild), embedded in ci-server
tools/migrate/        ci-migrate (separate Go module)
deploy/               docker-compose.yml, cloud-init.yaml, user-data.ps1, ci-agent.service,
                      install-agent.sh, install-agent.ps1
examples/             example pipelines, templates, scripts and a plugin
docs/                 design documents (index below)
test/e2e/             compose-based end-to-end scenario runner
```

Component-level detail is in [docs/architecture.md](docs/architecture.md).

## Development

The `Makefile` targets need Go 1.27: `make build`, `make test`, `make lint` (`go vet` and
`staticcheck`) and `make cross` (Linux and Windows `ci-agent` binaries in `bin/`). On a host
without Go, run any of them in the `golang:1.27` Docker image:

```sh
scripts/dev.sh make test
```

The script copies the working tree into the container and copies back the files the command
writes, so it works even when Docker cannot mount the repository's drive. On Windows, run it
from Git Bash.

The server's database tests need PostgreSQL 16. Start a disposable one first; it keeps its data
in memory, so nothing is written to the host:

```sh
scripts/testdb.sh start
scripts/dev.sh make test
scripts/testdb.sh stop
```

While it runs, `scripts/dev.sh` connects the toolchain container to it and makes a missing
database a test failure. Without it, the database tests are skipped with a message.

The server image builds from the repository root with
`docker build -f deploy/server.Dockerfile .`. It builds the web UI in a Node stage first, so the
image always carries it.

The web UI's JavaScript steps run in pinned Docker images through `scripts/web.sh`, so Node is
never needed on the host and `node_modules` never exists in the working tree:

```sh
make web                                # same as scripts/web.sh build
scripts/web.sh lock                     # regenerate web/package-lock.json from web/package.json
scripts/web.sh build                    # install from the lockfile, run the self-checks, build web/dist
scripts/web.sh e2e                      # the browser tests, against the test database and store
scripts/web.sh e2e flows/smoke.spec.js  # one spec
```

`make web` runs on the host and needs only Docker. Rebuild the server afterwards to embed the
bundle. A plain Go build needs no Node step: without a built bundle, the server serves a
placeholder page that names `make web`. Browser test reports, traces and screenshots land in
`bin/web-e2e/`.

## Documentation

**Design**

| Document | Contents |
|---|---|
| [docs/architecture.md](docs/architecture.md) | Requirements, components, end-to-end flow, storage, trade-offs, scale and failure modes |
| [docs/adr/](docs/adr/) | Architecture decision records: [0001 pull model](docs/adr/0001-pull-model-long-poll.md), [0002 git proxy](docs/adr/0002-git-creds-job-token-proxy.md), [0003 presigned URLs](docs/adr/0003-presigned-object-storage-urls.md), [0004 checks on environments](docs/adr/0004-checks-on-environments.md), [0005 redeploy guard](docs/adr/0005-redeploy-guard-plan-rewrite.md), [0006 scheduler leader](docs/adr/0006-scheduler-leader-skip-locked.md), [0007 task catalogue](docs/adr/0007-native-task-catalogue-plugin-sdk.md), [0008 shorthands](docs/adr/0008-shorthands-compile-to-tasks.md), [0009 git host status](docs/adr/0009-report-run-status-to-git-hosts.md), [0010 trigger polling](docs/adr/0010-poll-git-hosts-for-triggers.md), [0011 Plan format](docs/adr/0011-plan-format.md), [0012 sessions, tokens and route permissions](docs/adr/0012-sessions-tokens-and-route-permissions.md), [0013 agent registration, claims and liveness](docs/adr/0013-agent-registration-claims-and-liveness.md), [0014 git mirrors, proxy and trigger queue](docs/adr/0014-git-mirrors-proxy-and-trigger-queue.md), [0015 scheduler, deployments and status outbox](docs/adr/0015-scheduler-reconcile-deployments-and-status-outbox.md) |
| [docs/security.md](docs/security.md) | Threat model, secrets, masking, transport |
| [docs/roadmap.md](docs/roadmap.md) | Phase A, milestones M1–M15, open items |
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
| [docs/migration/README.md](docs/migration/README.md) | Converting existing pipeline YAML with `ci-migrate` |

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
| [docs/plugin-sdk.md](docs/plugin-sdk.md) | Writing task plugins (`task.yaml`, Node and PowerShell SDKs) |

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
| [deploy/](deploy/) | Agent bootstrap: `cloud-init.yaml`, `user-data.ps1`, `ci-agent.service` |

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). Product names used for
interoperability belong to their owners; see [docs/TRADEMARKS.md](docs/TRADEMARKS.md).

## Contributing

The project is being built milestone by milestone (see [docs/roadmap.md](docs/roadmap.md)). Comments on the design
are welcome as issues. Before you send code:

- Follow the naming rules in [docs/TRADEMARKS.md](docs/TRADEMARKS.md). The brand lint test
  enforces them.
- Put an SPDX header (`SPDX-License-Identifier: Apache-2.0`) on every source file.
- Use only dependencies under Apache-2.0, MIT, BSD or ISC licenses.
- Record every deliberate shortcut (a `shortcut:` code comment) in
  [docs/tech-debt.md](docs/tech-debt.md).
