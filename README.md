<img src="docs/assets/logo.svg" width="64" alt="">

# Minzo Dev

**Self-hosted CI/CD that your build and deployment machines pull work from — no inbound ports and no
stored SSH keys or WinRM passwords on your targets.** Published under Apache-2.0.

Minzo Dev receives git webhooks, compiles YAML pipelines, enforces access control and approval
gates, schedules work across pull-based agents, keeps immutable build artifacts, and ships a web UI.
Pipelines use the stage / job / step / deployment YAML style many teams already know — the same
keywords, templates, expressions and deployment strategies — implemented independently under
vendor-neutral names ([docs/TRADEMARKS.md](docs/TRADEMARKS.md)).

## Contents

- [Overview](#overview) — what it is, and why
- [Features](#features) — one section per capability
- [5-minute quick start](#5-minute-quick-start)
- [Deploy and operate the server](#deploy-and-operate-the-server)
- [Build and release the agent](#build-and-release-the-agent)
- [Reference](#reference) — every command, setting and screen
- [Repository layout](#repository-layout) · [Development](#development) · [Documentation](#documentation)
- [License](#license) · [Contributing](#contributing)

## Overview

### What it is

| Part | What it does |
|---|---|
| `minzo-server` (Go) | Receives git webhooks, compiles YAML pipelines, enforces access control and approval gates, schedules work, stores state in PostgreSQL and artifacts in S3-compatible storage. Serves the web UI. |
| `minzo-client` (Go) | Runs on build machines and deployment targets (Linux, Windows and macOS). Pulls jobs from the server over outbound HTTPS, runs the steps, streams logs back. |
| `minzo-migrate` (Go) | One-time converter for existing pipeline YAML. See [docs/migration/README.md](docs/migration/README.md). |

The binaries are `minzo-server`, `minzo-client` and `minzo-migrate`; the Go module path is
`minzo.dev/minzo`.

### Why

| Problem | How the platform addresses it |
|---|---|
| Deploy tools that push into servers need stored SSH keys or WinRM passwords. | Agents **pull** work over outbound HTTPS. Targets open no inbound ports, and the server stores no credentials for them. |
| Pipeline logic copied into every app repo drifts. | App repos stay thin and `extends` a central template repo through `resources.repositories`, pinned to a tag or SHA. Scripts (`.ps1`/`.sh`) live in git. |
| A YAML edit can remove a production gate. | Approvals, branch control, required templates and locks are configured on the **environment**, never in YAML. |
| Fleet deploys break everything at once. | `rolling` deployments with `maxParallel` as a count or a percentage. Rolling halts on the first failed batch and runs the `on.failure` rollback hook. |
| Rebuilding to roll back gives a different binary. | Artifacts are immutable. A redeploy of a historic run never builds or checks out app source; it deploys the stored package. |

## Features

Each section below is the high-level view: **what it is**, **how it works**, **how to use it**, and a
link to the deep documentation. The full command, setting and screen reference is in
[Reference](#reference).

### Pipelines as code

**What it is.** The full stage / job / step / deployment YAML language: stages, jobs, deployment
jobs, templates with typed parameters, `extends`, matrix and parallel jobs, output variables, and
three expression syntaxes — `${{ }}` compile-time, `$[ ]` runtime, `$(x)` macros.

**How it works.** A push fires a webhook; the server compiles the YAML into a resolved plan and
schedules its jobs onto agents. Templates are fetched from a central repo pinned to a tag or SHA, so
app repos stay thin and shared logic cannot drift.

**How to use it.** Point a pipeline at a repo and a YAML file (default `pipeline.yml`). Edit it in the
built-in editor: schema-aware completion of keys, task names and inputs; hover docs; validation as you
type and on demand; a **Visualize** graph of the stages and jobs; a task assistant; and an outline
that jumps to a stage, job or step.

See [docs/yaml-reference.md](docs/yaml-reference.md), [docs/expressions.md](docs/expressions.md) and
[docs/variables.md](docs/variables.md).

### Pull agents and pools

**What it is.** `minzo-client` runs jobs on build machines and deployment targets (Linux, Windows,
macOS) and belongs to one named **pool**. A job with `pool: <name>` runs on any agent of that pool
whose capabilities satisfy its `demands`.

**How it works.** The agent makes only **outbound HTTPS** calls: it registers once with a pre-shared
registration token, then heartbeats every 10 s and long-polls for one job at a time. A watchdog fails
the jobs of an agent that stops heartbeating. Targets open no inbound ports and hold no server
credentials.

**How to use it.** Create a registration token (**Tokens**, or `POST /api/regtokens`) scoped to a
pool, then install an agent. The install script does a **self-contained** install in the folder you
run it from — the binary, `_work` and config all live there — and names the service
`minzo.<pool>.<name>`, so **several agents run on one host**: put the script in another folder for
another agent.

```sh
# Linux, from the folder you want the agent in (or run with no arguments to be prompted):
sudo ./install-agent.sh https://ci.example.internal mz_xxx linux-pool [agent-name]
```

```powershell
# Windows, elevated PowerShell (or no parameters to be prompted):
.\install-agent.ps1 -Url https://ci.example.internal -Token mz_xxx -Pool windows
```

**Environment tags.** Tags belong to an agent's **environment resource**, not to the agent: an agent
gets tags only when it joins an environment (`configure --environment <project/env> --tags a,b`).
`install-agent.sh` has no environment or tags option; `install-agent.ps1` takes `-Environment` and
`-Tags` but does not prompt for them. To add them after the install:

- **The agent is already in the environment:** Environments → the environment → **Resources** →
  **Edit tags** (`environments.resources.edit`). The change applies to jobs that start after it.
- **The agent never joined one:** there is no "Add resource" in the UI, so re-register it with the
  same pool and name. It keeps its id and history and gets a new secret; this spends one token use.
  The token must allow that environment, and if it is marked **Only its own agents** it must be the
  token that registered this agent. From the agent's folder, as the user who installed it (not with
  `sudo`: the service runs as that user and must be able to read the new key):

  ```sh
  sudo systemctl stop minzo.<pool>.<name>
  MZ_AGENT_CONFIG_DIR="$PWD" MINZO_TOKEN=mz_xxx ./minzo-client configure \
    --url https://ci.example.internal --pool <pool> --name <name> --work "$PWD/_work" \
    --environment <project/env> --tags web,api
  sudo systemctl start minzo.<pool>.<name>
  ```

Labels a job's `demands:` match are **capabilities**, not tags: an admin edits them at any time in
**Pools and agents**, with no re-registration.

The default single-agent fleet install (fixed paths, the `minzo` service, cloud-init / user-data) is
unchanged. See [docs/agents.md](docs/agents.md).

### Environments and approvals

**What it is.** An **environment** (such as `production`) is a named deployment target with its agent
resources, tags, deployment history, and the **checks** that guard it.

**How it works.** Checks live on the environment, never in the pipeline YAML, so a YAML edit cannot
remove a gate. An **approval** check holds the stage in **Pending Approval** until a Release Manager
or Admin approves it on the run page; self-approval is blocked by default. Other checks: branch
control, required template, business hours, and an exclusive lock.

**How to use it.** Create an environment under **Environments**, add its checks, and reference it from
a deployment job. An agent can also join an environment as a `virtualMachine` resource with tags that
deployment jobs select by.

See [docs/environments-and-approvals.md](docs/environments-and-approvals.md).

### Deployment strategies

**What it is.** How a deployment job rolls out across its targets: `runOnce` (all at once) or
`rolling` with `maxParallel: N` or `"x%"`.

**How it works.** Rolling deploys in batches and **halts on the first failed batch**, then runs the
`on.failure` rollback hook. Lifecycle hooks run in order: `preDeploy`, `deploy`, `routeTraffic`,
`postRouteTraffic`, and `on.failure` / `on.success`.

**How to use it.** Set `strategy:` on the deployment job. See
[docs/deployment-strategies.md](docs/deployment-strategies.md).

### Immutable artifacts and redeploy

**What it is.** Build outputs stored once and never rewritten, plus a redeploy that ships a historic
build without rebuilding it.

**How it works.** Artifacts go to S3-compatible storage through presigned URLs; the database row is
insert-only. A redeploy of a past run never checks out app source or rebuilds — it deploys the stored
package — and the run is flagged `isRedeploy`. Retention keeps recent and pinned runs
([retention leases](docs/artifacts-and-redeploy.md#retention-leases)).

**How to use it.** Publish with `ArtifactPublish@1`. To deploy a past build again, use **Rerun** on its
deploy stage (same run, new attempt) or **Roll back** on the Environment page (a new redeploy run). See
[docs/artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md).

### Tasks and the plugin SDK

**What it is.** A built-in catalogue of tasks (checkout, scripts, build/test/CLI tasks, installers,
Docker, deployment tasks) plus a plugin SDK to add your own in Node, PowerShell or a native process.

**How it works.** Tier-1 tasks are built into the agent. Plugin tasks ship as a bundle
(`task.yaml` + handler) imported with `minzo-server task import`; the agent fetches and caches the
bundle at run time. Tasks declare `demands` so the scheduler only sends them to capable agents.

**How to use it.** Reference a task as `- task: Name@version`. See
[docs/tasks/README.md](docs/tasks/README.md) and [docs/plugin-sdk.md](docs/plugin-sdk.md).

> **Remote-login tasks** (SSH/WinRM: `SshCommand@1`, `RemotePowerShell@1`, `IISRemoteDeploy@1`, …)
> break the pull-only model and are off until an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. See
> [docs/security.md](docs/security.md#remote-login-tasks).

### Container jobs

**What it is.** Running a job's steps inside containers on a Linux agent with Docker: `container:`,
`services:` and a per-step `target:`.

**How it works.** The compiler adds the demand `containerJobs`, which only a Linux agent with the
`docker` CLI reports. The agent creates a per-job network, pulls images, starts service and job
containers, and runs each step with `docker exec` as the agent's uid. Folders mount at the same
paths, so path variables mean the same inside and outside the container.

**How to use it.** Add `container:` to a job on a Docker-capable Linux pool. See
[docs/agents.md](docs/agents.md#container-jobs).

### Git hosts and triggers

**What it is.** Per-connection integration with GitHub, GitLab, `ms-git-repos` and generic git.

**How it works.** Each git connection has a trigger mode: `webhook`, `poll` or `both`. Git
credentials stay on the server; agents fetch through a **job-token proxy** and can only fetch SHAs
pinned at compile time. The server can also report run status back as a required check.

**How to use it.** Add a connection under **Connections** with its credentials and webhook secret,
then register the webhook `https://<public-url>/api/hooks/<connectionId>` on the host. See
[docs/git-hosts.md](docs/git-hosts.md).

### Role-based access control

**What it is.** Roles that admins define from a fixed permission catalogue. Each grant covers **All**
items or the user's **Own**, held globally or per project. A menu or screen shows only to a user whose
role holds that screen's `.view` permission.

**How it works.** Permissions are judged at global, project or any scope; the catalogue is fixed per
build and grants live in `role_grants`. The first global Admin is created once from a setup token at
`/signup`.

**How to use it.** Define roles under **User management > Roles**, assign them under **Users**,
globally or per project. See [docs/rbac.md](docs/rbac.md).

### Single sign-on and two-step sign-in

**What it is.** OpenID Connect providers (Entra ID, Keycloak, Okta, Google) and plain OAuth 2.0, with
group-to-role mapping; plus authenticator-app (TOTP) codes for local accounts.

**How it works.** Add a provider under **Organization preferences > Single sign-on**. Group mappings
apply at every sign-in; roles assigned by hand are never touched. "Require SSO" leaves password
sign-in only for global Admins (break-glass). TOTP adds a code step after the password, with 10
single-use recovery codes.

**How to use it.** Register an app at the provider, paste the client ID/secret and the redirect URI
`<MZ_PUBLIC_URL>/api/auth/oidc/callback`, set scopes and group mappings. For TOTP, each user sets it
up under **My account > Two-step sign-in**. See [docs/sso.md](docs/sso.md).

### Notifications

**What it is.** Run, approval, deployment and agent events delivered to email, Slack, Microsoft Teams,
Discord, Google Chat, Telegram or any webhook — plus personal notifications for the runs you queue.

**How it works.** Each app gets its own message with status, branch, who queued the run, duration and
a link. URLs and bot tokens are encrypted and never shown again. Email needs the organization's SMTP
settings.

**How to use it.** Add channels under **Notifications** (per project) and set your personal ones under
**My account**. See [docs/notifications.md](docs/notifications.md).

### Database backup and restore

**What it is.** Scheduled, encrypted PostgreSQL backups to an S3 bucket or a local folder, with
restore into a fresh container or a running server.

**How it works.** A backup is a `pg_dump` custom-format archive encrypted for one X25519 **public
key** with AES-256-GCM in chunks, so a cut or changed file is detected. The server stores only the
public key; only the holder of the **private key** can read a backup. **Not** backed up: artifacts and
cache in the object store, and `MZ_MASTER_KEY` — back those up separately.

**How to use it.**

1. Make a key pair and keep the private key offline:
   ```sh
   docker run --rm -v "$PWD:/k" minzo-server:local backup keygen --out /k/backup.key
   # prints the public key; backup.key is the private key (mode 0600)
   ```
2. **Organization > Database backups > Destinations** — add an S3 bucket (not `MZ_S3_BUCKET`) or a
   local folder under `MZ_BACKUP_DIR`, and **Test** it.
3. **Jobs** — add a job with the destination, a 5-field UTC cron, how many to keep, and the public
   key. **Run now** once and confirm the history row says succeeded.

**Restore into a fresh container** (new server or disaster recovery). The target database must be
empty; the command refuses a database that has tables unless `--force`:

```sh
cd deploy/server
docker compose up -d postgres            # the database only, not the server
docker compose run --rm -v "$PWD/backup.key:/k/backup.key:ro" server \
  restore --key /k/backup.key --destination-url s3://<bucket>/<object-key>
docker compose up -d                     # start the server
```

Use `--file <path>` instead of `--destination-url` for a local file.

**Restore on a running server** (Database backups > Jobs > history row > **Restore**; needs
`backups.restore`): upload the private key (kept in memory only) and type the database name to
confirm; the server first takes a **safety backup**, enters maintenance mode (others get `503`),
restores in **one transaction** (any failure rolls back and current data stays), then runs migrations
and restarts.

Restoring is destructive and reversible only through that safety backup. The restore **replaces** all
current data — every user and session included, so everyone signs in again. Run the restored server
with the **same `MZ_MASTER_KEY`** as when the backup was made, or the stored secrets will not decrypt;
the restore refuses a different key unless you pass `--accept-master-key-mismatch`. A backup from a
**newer** server is refused.

Full guide: [docs/backup-and-restore.md](docs/backup-and-restore.md).

### Retention, audit log, and the in-app Guide

**What it is.** Per-project retention of runs and logs, a tamper-evident audit log, and the task and
pipeline documentation inside the app.

**How it works.** Retention inherits from an organization default (**Housekeeping**) and prunes by age
and count, keeping pinned and recent runs. The audit log is a hash chain verified by
`minzo-server audit verify`, with CSV export. The **Guide** (book icon) serves every task's docs and
the pipeline references in-app.

**How to use it.** Set defaults under **Organization preferences > Housekeeping** and per-project
limits under **Retention**; read the audit log under **Audit log**. See
[docs/security.md](docs/security.md#audit-log-integrity).

### MCP endpoint for assistants

**What it is.** A Model Context Protocol endpoint (`POST /api/mcp`) so an assistant such as Claude Code
can read the server and queue, cancel or rerun work.

**How it works.** It takes an **API token** only (never a browser session) and is on by default;
`MZ_MCP_ENABLED=false` makes it answer `404`. See [docs/api/mcp.md](docs/api/mcp.md).

### Safety (cross-cutting)

A heartbeat watchdog fails stale jobs; secrets are masked on the agent and again on the server;
`on.failure` hooks roll back; and every connection is TLS. See [docs/security.md](docs/security.md).

## 5-minute quick start

The steps below use the web UI; every step has an API equivalent ([docs/api/rest.md](docs/api/rest.md)).

**1. Start the server stack** (PostgreSQL, S3-compatible storage, `minzo-server`). The stack needs a
TLS certificate in `deploy/server/tls/server.crt` and `deploy/server/tls/server.key` (the folder is
gitignored); see [Make the TLS certificate](#2-make-the-tls-certificate):

```sh
git clone <repository-url> minzo
cd minzo/deploy/server
mkdir -p tls   # then copy server.crt and server.key into it
./setup.sh https://localhost:8443   # writes .env with random secrets and starts the stack
```

**2. Create the first admin.** `setup.sh` prints a **setup token** once, at the end. Open
`https://localhost:8443/signup`, paste the token, and choose the first administrator's name, email and
password. Lost the token? See [Create the first admin](#4-create-the-first-admin).

**3. Create a registration token.** In the UI, open **Tokens**, create a token with **Auto-create**
and the new pool `linux-docker-builds`, and copy it (`mz_…`, shown once). API: `POST /api/regtokens`.

**4. Register an agent** on a Linux machine with git 2.31 or later. The machine must trust the
server's certificate (add it to the system trust store if it is self-signed):

```sh
sudo curl -fsSL https://localhost:8443/download/minzo-client-linux-amd64 -o /usr/local/bin/minzo-client
sudo chmod 0755 /usr/local/bin/minzo-client
sudo minzo-client configure --url https://localhost:8443 --token mz_xxx --pool linux-docker-builds --name dev-01
sudo minzo-client run     # foreground; use "minzo-client service install" for a service
```

The agent appears as **online** under **Pools and agents** within one heartbeat (10 s). For a
permanent service — and to run several agents on one machine — use `install-agent.sh` /
`install-agent.ps1` instead (see [Pull agents and pools](#pull-agents-and-pools)).

> The agent refuses `http://` URLs unless configured with `--insecure-dev`, for local development only.

**5. Add a pipeline.** Under **Projects** create and select a project; under **Connections** add a git
connection with its credentials and webhook secret; under **Pipelines** create a pipeline pointing at
your repo (YAML path defaults to `pipeline.yml`); then add the webhook
`https://<public-url>/api/hooks/<connectionId>` on the git host with the same secret.

**6. Push** this file as `pipeline.yml` ([examples/hello-world/pipeline.yml](examples/hello-world/pipeline.yml)):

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

The push fires the webhook, the server compiles the pipeline, and the agent claims the job. Watch the
live log on the run page. Next steps: a rolling production deployment with an approval gate is in
[examples/dotnet-iis-app/](examples/dotnet-iis-app/pipeline.yml) and
[examples/templates-repo/](examples/templates-repo/).

## Deploy and operate the server

Everything here runs on the server host, in `deploy/server`, with Docker and Compose v2. The
step-by-step reference — every variable, the leader lock, pooling and proxy notes — is in
[docs/configuration.md](docs/configuration.md).

### 1. Choose what runs: COMPOSE_PROFILES

One `docker-compose.yml` serves every deployment; `COMPOSE_PROFILES` in `.env` decides which built-in
services run. Leave a profile out to point at an external service instead.

| `COMPOSE_PROFILES` | Database | Object store |
|---|---|---|
| `local-db,local-s3` | built-in PostgreSQL | built-in SeaweedFS |
| `local-db` | built-in PostgreSQL | external S3 (AWS, OCI, …) |
| `local-s3` | external PostgreSQL | built-in SeaweedFS |
| *(empty)* | external PostgreSQL | external S3 |

`setup.sh` sets this from the environment (`local-db` unless `MZ_DATABASE_URL` names an external
database, plus `local-s3` when `MZ_S3_ENDPOINT=http://objects:8333`), so the default
`./setup.sh <url>` runs everything on one host. For external PostgreSQL, create an empty 16+ database
and set `MZ_DATABASE_URL=postgres://ci:<password>@<host>:5432/ci?sslmode=require`; connect directly or
with session pooling, never transaction pooling. For external S3, create the bucket and set
`MZ_S3_ENDPOINT`/`MZ_S3_BUCKET`. Details and managed-provider notes:
[docs/configuration.md](docs/configuration.md).

### 2. Make the TLS certificate

The server serves HTTPS only (or plain HTTP behind a TLS-terminating proxy, with
`./setup.sh <url> --no-tls`). It reads `server.crt` and `server.key` from `deploy/server/tls/`.
Use a certificate from your company CA whose Subject Alternative Names list every name and IP people
and agents use, or a self-signed certificate for testing — the `openssl` recipe, the agent
trust-store commands, and the key file owner (`65532`) the server needs are in
[docs/configuration.md#tls](docs/configuration.md#tls).

### 3. Start the stack

```sh
cd deploy/server
./setup.sh https://ci.example.internal:8443   # add --no-tls behind a reverse proxy
```

`setup.sh` writes `.env` with random secrets only when none exists, builds and starts the stack,
waits for the server, then prints the first-run setup token. An existing `.env` must already carry
`COMPOSE_PROFILES` and `MZ_DATABASE_URL`, or the build fails.

### 4. Create the first admin

An install with nobody in it prints a **setup token** at start; `/signup` turns it into the first
global Admin. `setup.sh` prints it last; a hand-started stack logs it. Scrolled past it?

```sh
docker compose exec server /minzo-server setup-token            # the current token
docker compose exec server /minzo-server setup-token --rotate   # a new one
```

Use `exec`, not `run`. The token lasts 24 hours and works once; after the first claim, `/signup` and
`setup-token` answer `404` — use forced recovery below instead. Without a browser:
`docker compose run --rm server bootstrap-admin --username admin` prints a one-time password.

Afterwards: back up `.env`, above all `MZ_MASTER_KEY` (it decrypts every stored secret and cannot be
recovered), and create a named account per person under **Users**, keeping the first for recovery.

### 5. Reset a forgotten password

- **One user, an admin can still sign in:** **Users** > the user > **Reset password** (shows a
  one-time password once; the same screen resets two-step sign-in).
- **Every admin locked out (forced recovery):**
  ```sh
  docker compose run --rm server bootstrap-admin --username admin --force
  ```
  It prints a new one-time password, re-enables that user as a global Admin, ends their sessions and
  API tokens, keeps their project roles, and writes an `auth.bootstrap_admin` audit row. Any name
  works. Only someone with Docker access on the host can run it — treat that as admin access. If
  two-step sign-in blocks every admin, recover with a new name: `bootstrap-admin --username recovery
  --force` creates a fresh Admin without it.

Full operational detail (recovery, two-step edge cases): [docs/configuration.md](docs/configuration.md)
and [docs/sso.md](docs/sso.md).

## Build and release the agent

You build the agent and import it on the dashboard; the server image carries no agent binaries.

### 1. Build the binaries

Run `build-agents.sh` in the Go toolchain image from `deploy/client`. `VERSION` is stamped into the
binaries and every file name; it defaults to `1.0.1`. Bump it for every build: a version already
imported is refused (`409`), and agents only update to a newer one.

```sh
cd deploy/client
docker run --rm -e VERSION=1.0.3 -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
```

On Windows Git Bash, stop the path mangling of `/src` and `-w` with `MSYS_NO_PATHCONV=1` and a
Windows-style volume path:

```sh
MSYS_NO_PATHCONV=1 docker run --rm -e VERSION=1.0.3 -v "$(pwd -W):/src" -w /src golang:1.27 sh build-agents.sh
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
restart, and older versions stay for rollback. The `/download/` names then resolve to the newest
version. Until the first import there is no agent to download, so import before installing agents.

`deploy/server/agents/` holds only `install-agent.sh` and `install-agent.ps1` (the fallback the image
serves at `/download/`). `make-deploy-bundle.ps1` keeps them in sync with `deploy/client`, copying a
script only when its SHA-256 differs, and the deploy bundle ships just those two in `agents/`.

See [docs/agents.md](docs/agents.md#building-and-publishing-agent-binaries).

## Reference

Every command, setting and screen, with upgrade notes, lives in the deep docs:

| Reference | Document |
|---|---|
| Server commands, environment variables, first-run setup, upgrade notes, demo data, TLS | [docs/configuration.md](docs/configuration.md) |
| Agent commands, `configure` flags, agent environment variables, file locations | [docs/configuration.md#agent](docs/configuration.md#agent), [docs/agents.md](docs/agents.md) |
| Web UI screens and menus, and the API each screen calls | [docs/web-ui.md](docs/web-ui.md) |
| REST API | [docs/api/rest.md](docs/api/rest.md) |
| Agent ⇄ server protocol | [docs/api/agent-protocol.md](docs/api/agent-protocol.md) |

The required server settings are `MZ_DATABASE_URL`, `MZ_PUBLIC_URL`, `MZ_MASTER_KEY` and
`MZ_S3_BUCKET` (the last three for `serve`); `migrate`, `bootstrap-admin` and `audit verify` run
without them. A transaction-pooling proxy in front of PostgreSQL breaks the server — connect directly
or use session pooling. Error messages never show the `MZ_DATABASE_URL` password or `MZ_MASTER_KEY`.

## Repository layout

The server and the agent are two Go modules that share the module path `minzo.dev/minzo`. Each test
sits next to the code it checks.

```
LICENSE  NOTICE  README.md
deploy/server/        the server module and its install folder
  cmd/minzo-server/   serve | migrate | bootstrap-admin | setup-token | audit verify | version
  internal/pipeline/      schema, template, expr, plan, cron
  internal/protocol/      agent <-> server DTOs (versioned "v1"), also in deploy/client
  internal/mask/          secret masker, also in deploy/client
  internal/httptask/      HttpRequest@1, also in deploy/client
  internal/lint/          brand-word, SPDX and licence lint tests
  internal/server/        api, auditchain, auth, checks, cli, compiler, config, cronrunner,
                          dispatcher, gitprovider, gitproxy, guide, leader, objects, rbac,
                          retention, runs, scheduler, secrets, servertasks, store, tasks, watchdog
  migrations/             SQL migrations (0001_init.sql ...)
  web/                    React SPA (Vite, Tailwind CSS), embedded in minzo-server; e2e/ holds
                          the browser tests
  test/e2e/               end-to-end scenario on real containers (run.sh)
  scripts/                dev.sh, testdb.sh, web.sh, combined.sh
  Dockerfile  docker-compose.yml  setup.sh  agents/ (agent binaries)
deploy/client/        the agent module and its install folder
  cmd/minzo-client/   configure | run | service install/uninstall | version
  internal/agent/         config, registration, heartbeat, poll, capabilities, service,
                          executor (workspace, tasks, logging commands, git)
  sdk/                    plugin task SDKs (Node, PowerShell), embedded in minzo-client
  build-agents.sh  install-agent.sh/.ps1  cloud-init.yaml  user-data.ps1  minzo.service
examples/             example pipelines, templates, scripts and a plugin
docs/                 documentation (index below)
tools/migrate/        minzo-migrate, a separate Go module
```

Component-level detail is in [docs/architecture.md](docs/architecture.md).

## Development

Every command runs in Docker, so the host needs only Docker and, on Windows, Git Bash.
`scripts/dev.sh` runs one command in the `golang:1.27` image. Each module's own tests:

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

The server image builds with `docker build -t minzo-server:local deploy/server` (the Dockerfile builds
the web UI first). `minzo-migrate` is a separate module in `tools/migrate/`:

```sh
cd tools/migrate && go test ./... && go build -o minzo-migrate .
```

## Documentation

**Design & internals:** [architecture.md](docs/architecture.md), [flowcharts.md](docs/flowcharts.md),
[security.md](docs/security.md).

**Pipeline authors:** [yaml-reference.md](docs/yaml-reference.md),
[expressions.md](docs/expressions.md), [variables.md](docs/variables.md),
[logging-commands.md](docs/logging-commands.md),
[deployment-strategies.md](docs/deployment-strategies.md),
[environments-and-approvals.md](docs/environments-and-approvals.md),
[artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md), [tasks/README.md](docs/tasks/README.md),
[migration/README.md](docs/migration/README.md).

**Operators & integrators:** [agents.md](docs/agents.md), [rbac.md](docs/rbac.md),
[configuration.md](docs/configuration.md), [backup-and-restore.md](docs/backup-and-restore.md),
[sso.md](docs/sso.md), [git-hosts.md](docs/git-hosts.md), [runbooks/](docs/runbooks/),
[web-ui.md](docs/web-ui.md), [api/rest.md](docs/api/rest.md),
[api/agent-protocol.md](docs/api/agent-protocol.md), [plugin-sdk.md](docs/plugin-sdk.md).

**Examples:** [hello-world](examples/hello-world/pipeline.yml) (smallest),
[dotnet-iis-app](examples/dotnet-iis-app/pipeline.yml) (thin app that `extends` a template; rolling
IIS deploy with a gate), [templates-repo](examples/templates-repo/) (central template repo),
[docker-api-app](examples/docker-api-app/pipeline.yml) (Linux Docker fleet),
[library-ci](examples/library-ci/pipeline.yml) (matrix, outputs),
[nightly-db-maintenance](examples/nightly-db-maintenance/pipeline.yml) (agentless, schedules),
[plugins/webhook-notify](examples/plugins/webhook-notify/) (plugin task),
[environment-checks](examples/environment-checks/production.json) (a check list).

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). Product names used for
interoperability belong to their owners; see [docs/TRADEMARKS.md](docs/TRADEMARKS.md).

## Contributing

Issues and pull requests are welcome. Before you send code:

- Follow the naming rules in [docs/TRADEMARKS.md](docs/TRADEMARKS.md). The brand lint test enforces
  them.
- Put an SPDX header (`SPDX-License-Identifier: Apache-2.0`) on every source file.
- Use only dependencies under Apache-2.0, MIT, BSD or ISC licenses.
