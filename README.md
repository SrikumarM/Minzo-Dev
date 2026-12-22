<img src="docs/assets/logo.svg" width="64" alt="Minzo Dev logo">

# Minzo Dev – Self-Hosted CI/CD Without Parallel Job Limits

[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8.svg?logo=go&logoColor=white)](deploy/server/go.mod)
[![Agents: Linux, Windows, macOS](https://img.shields.io/badge/agents-Linux%20%7C%20Windows%20%7C%20macOS-4b5ba6.svg)](docs/agents.md)
[![Server: Docker Compose](https://img.shields.io/badge/server-Docker%20Compose-2496ED.svg?logo=docker&logoColor=white)](deploy/server/docker-compose.yml)
[![GitHub stars](https://img.shields.io/github/stars/SrikumarM/Minzo-Dev?style=social)](https://github.com/SrikumarM/Minzo-Dev)

**Run YAML CI/CD pipelines on your own machines, as many jobs at once as you have agents: no
per-parallel-job fee, no hosted-agent quota, and no inbound ports on your servers.**

- **The problem:** hosted CI services meter how many jobs run at once. On a free tier a second
  job waits, or nothing runs until a parallel job is granted or bought.
- **Who it is for:** DevOps and platform teams that build and deploy on their own Linux, Windows
  or macOS machines, on-premises or in their own cloud account.
- **How it works:** `minzo-server` compiles your `pipeline.yml` into jobs, and `minzo-client`
  agents pull them over outbound HTTPS. Each online agent runs one job, so ten agents run ten jobs
  in parallel.

Pipelines use the stage / job / step / deployment YAML style many teams already know (the same
keywords, templates, expressions and deployment strategies), implemented independently under
vendor-neutral names ([docs/TRADEMARKS.md](docs/TRADEMARKS.md)). Published under Apache-2.0.

## Contents

- [Problem: "No hosted parallelism has been purchased or granted"](#problem-no-hosted-parallelism-has-been-purchased-or-granted)
- [Hosted CI vs. Minzo Dev](#hosted-ci-with-metered-parallel-jobs-vs-minzo-dev)
- [Quick start](#quick-start) · [Architecture](#architecture)
- [How it works under the hood](#how-it-works-under-the-hood)
- [Features](#features) · [Tasks](#tasks) · [Configuration reference](#configuration-reference)
- [Limitations and trade-offs](#limitations-and-trade-offs) · [FAQ and troubleshooting](#faq-and-troubleshooting)
- [Deploy and operate the server](#deploy-and-operate-the-server) · [Build and release the agent](#build-and-release-the-agent)
- [Reference](#reference) · [Repository layout](#repository-layout) · [Development](#development) · [Documentation](#documentation)
- [License](#license) · [Contributing](#contributing)

## Problem: "No hosted parallelism has been purchased or granted"

Hosted CI services sell concurrency as **parallel jobs**. A free tier may give you one job at a
time, a monthly cap on build minutes, or nothing until a grant is approved. A run then queues
behind the last one, or fails with an error such as:

> No hosted parallelism has been purchased or granted.

On some services your own self-hosted agents also count against a parallel-job quota, so adding
machines does not add concurrency by itself.

Minzo Dev has no such meter. It is open source and runs entirely on infrastructure you control.
Concurrency is the number of agents you run, and a `matrix` or `parallel` job fans out across all
of them.

## Hosted CI with metered parallel jobs vs. Minzo Dev

| | Hosted CI with metered parallel jobs | Minzo Dev |
|---|---|---|
| Cost of concurrency | Paid per parallel job, plus build minutes on hosted agents | No license fee. You pay only for the machines you run. |
| Concurrency limit | The parallel jobs your plan grants | The online agents that match a job's pool and demands |
| Free-tier behavior | One job at a time, or none until a grant is approved | No tiers |
| Where jobs run | Vendor-hosted VMs, or your agents counted against the quota | Your Linux, Windows and macOS machines, with several agents per host |
| Network | Agents call the vendor's service | Agents call your server over outbound HTTPS. Targets open no inbound port. |
| Setup time | Minutes, with no server to run | About 5 minutes with `setup.sh` (Docker Compose: server, PostgreSQL and, when you ask for it, an S3-compatible store) |
| YAML changes | Not applicable | Same stage / job / step / deployment style. Existing files are converted once with `minzo-migrate`, which reports anything it cannot convert. |
| Code, logs and secrets | Stored with the vendor | Kept in your PostgreSQL and object store. Secrets are encrypted with your own `MZ_MASTER_KEY`. |
| Production gates | Varies | Approvals, branch control and locks live on the environment, not in YAML |

## Quick start

A `pipeline.yml` that runs six jobs at once on six agents. Jobs in a stage run in parallel unless
`dependsOn` orders them:

```yaml
trigger: [ main ]

pool: linux-docker-builds

jobs:
  - job: Test
    strategy:
      parallel: 4                     # four copies, each on its own free agent
    steps:
      - checkout: self
      - bash: ./run-tests.sh --shard $(System.JobPositionInPhase) --of $(System.TotalJobsInPhase)

  - job: Build
    strategy:
      matrix:
        linux:   { poolName: linux-docker-builds }
        windows: { poolName: windows-builds }
    pool: $(poolName)                 # each leg runs on its own pool
    steps:
      - checkout: self
      - script: echo "Building on $(Agent.Name) ($(Agent.OS))"
```

The steps below use the web UI. Every step also has an API call ([docs/api/rest.md](docs/api/rest.md)).

**1. Start the server stack** (PostgreSQL, S3-compatible storage, `minzo-server`). It needs a
TLS certificate in `deploy/server/tls/server.crt` and `deploy/server/tls/server.key`; that folder
is gitignored. See [Make the TLS certificate](#2-make-the-tls-certificate). The three `MZ_S3_` values
turn on the built-in object store; to use an external bucket, see
[Choose what runs](#1-choose-what-runs-compose_profiles).

```sh
git clone https://github.com/SrikumarM/Minzo-Dev.git minzo
cd minzo/deploy/server
mkdir -p tls                          # then copy server.crt and server.key into it
# writes .env with random secrets and starts the stack
MZ_S3_ENDPOINT=http://objects:8333 MZ_S3_PUBLIC_ENDPOINT=http://localhost:8333 MZ_S3_ACCESS_KEY=ci \
  ./setup.sh https://localhost:8443
```

**2. Create the first admin.** At the end, `setup.sh` prints a **setup token** once. Open
`https://localhost:8443/signup`, paste the token, and choose the first administrator's name, email
and password. If you lost the token, see [Create the first admin](#4-create-the-first-admin).

**3. Create a registration token.** In the UI, open **Tokens** and create a token with
**Auto-create** and the new pool `linux-docker-builds`. Copy the token (`mz_…`); it is shown only
once. API: `POST /api/regtokens`.

**4. Register an agent** on a Linux machine with git 2.31 or later. The server carries no agent
binaries, so first build and import one ([Build and release the agent](#build-and-release-the-agent));
until then the download answers `404`. The machine must trust the server's certificate; if it is self-signed, add it to the system trust store:

```sh
sudo curl -fsSL https://localhost:8443/download/minzo-client -o /usr/local/bin/minzo-client
sudo chmod 0755 /usr/local/bin/minzo-client
sudo minzo-client configure --url https://localhost:8443 --token mz_xxx --pool linux-docker-builds --name dev-01
sudo minzo-client run                 # foreground; "minzo-client service install" for a service
```

Within one heartbeat (10 s), the agent shows as **online** under **Pools and agents**. For a
permanent service, and to run several agents on one machine, use `install-agent.sh` or
`install-agent.ps1` instead (see [Pull agents and pools](#pull-agents-and-pools)). Register more
agents the same way to run more jobs at once.

> The agent refuses `http://` URLs unless configured with `--insecure-dev`. Use that for local
> development only.

**5. Add a pipeline.**
- Under **Projects**, create and select a project.
- Under **Connections**, add a git connection with its credentials and webhook secret.
- Under **Pipelines**, create a pipeline that points at your repo. The YAML path defaults to
  `pipeline.yml`.
- On the git host, add the webhook `https://<public-url>/api/hooks/<connectionId>` with the same
  secret.

**6. Push** the file above as `pipeline.yml`, or start with the smallest example,
[examples/hello-world/pipeline.yml](examples/hello-world/pipeline.yml):

```sh
git add pipeline.yml && git commit -m "Add pipeline" && git push
```

The push fires the webhook, the server compiles the pipeline, and the agents claim its jobs. Watch
the live logs on the run page. For a rolling production deployment with an approval gate, see
[examples/dotnet-iis-app/](examples/dotnet-iis-app/pipeline.yml) and
[examples/templates-repo/](examples/templates-repo/).

**Coming from another YAML pipeline service?** Convert each file once, then review the report of
what could not be converted ([docs/migration/README.md](docs/migration/README.md)):

```sh
minzo-migrate convert -i old-pipeline.yml -o pipeline.yml
```

## Architecture

The agents pull work, so no job waits on a license slot: each free agent claims the next job it
can run.

```mermaid
flowchart LR
  dev([git push]) --> host[Git host<br/>GitHub, GitLab, generic git]
  host -- webhook --> api

  subgraph server[minzo-server]
    api[Webhook and API] --> compiler[Compiler<br/>pipeline.yml to plan]
    compiler --> queue[(Job queue<br/>PostgreSQL)]
  end

  a1[Agent 1<br/>Linux] -- claims a job<br/>outbound HTTPS --> queue
  a2[Agent 2<br/>Linux] -- claims a job --> queue
  a3[Agent 3<br/>Windows] -- claims a job --> queue
  a4[Agent N<br/>any OS] -- claims a job --> queue

  a1 & a2 & a3 & a4 -- logs and status --> api
  a1 & a2 & a3 & a4 -- artifacts --> s3[(S3-compatible<br/>object store)]
```

## How it works under the hood

### From push to running jobs

1. **Trigger.** A git push or pull request fires a webhook, or the server polls the git host. A
   schedule or another pipeline finishing can start a run too.
2. **Compile.** The server reads `pipeline.yml` and its templates, pinned to a tag or SHA, and
   compiles them into a resolved plan. Errors stop the run before any agent is used.
3. **Schedule.** Each job becomes one **dispatch**. A matrix leg and a `parallel` slot each get
   their own dispatch. A dispatch is queued as soon as the jobs it depends on finish.
4. **Claim.** Every agent long-polls the server and claims one dispatch at a time from its pool,
   when its capabilities meet the job's `demands`. The server allows one running dispatch per agent.
5. **Run.** The agent checks out the pinned commit through the server's job-token git proxy, runs
   the steps, and streams masked logs back. A heartbeat watchdog fails the jobs of an agent that
   goes silent.
6. **Publish and deploy.** Artifacts go to the object store once and are never rewritten.
   Deployment jobs roll out in batches to the environment's targets, behind its approval and lock
   checks.

### How many jobs run at once

- **Across the server:** no fixed limit. The count is the number of online agents that are free and
  match.
- **Per job:** `strategy.maxParallel` caps how many matrix legs or parallel slots run at the same
  time. `strategy.rolling.maxParallel` sets a deployment's batch size, as a count or a percentage.
- **Per machine:** one agent runs one job, but one host can hold several agents. Each lives in its
  own folder with its own service, named `minzo.<pool>.<name>` (a branded binary uses its own name
  in place of `minzo`).
- **When a job waits:** the run page says why. Examples: no agent of the pool is online, all of
  them are busy (and with which pipeline), no idle agent meets the job's demands, or some number
  of jobs are ahead in the queue.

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
| Hosted CI meters parallel jobs, so builds queue behind each other. | Concurrency is the number of agents you run. No license or quota limits it. |
| Deploy tools that push into servers need stored SSH keys or WinRM passwords. | Agents **pull** work over outbound HTTPS. Targets open no inbound ports, and the server stores no login for them. |
| Pipeline logic copied into every app repo drifts. | App repos stay thin and use `extends` on a central template repo through `resources.repositories`, pinned to a tag or SHA. Scripts (`.ps1`/`.sh`) live in git. |
| A YAML edit can remove a production gate. | Approvals, branch control, required templates and locks are configured on the **environment**, never in YAML. |
| Fleet deploys break everything at once. | `rolling` deployments with `maxParallel` as a count or a percentage. Rolling halts on the first failed batch and runs the `on.failure` rollback hook. |
| Rebuilding to roll back gives a different binary. | Artifacts are immutable. Rerunning the deploy stage of a historic run never rebuilds; it deploys the stored package. |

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
whose capabilities satisfy its `demands`. A pool's **Settings** can limit it to some projects, and
keep the agents of an environment for that environment's deployments ([agents.md](docs/agents.md)).

**How it works.** The agent makes only **outbound HTTPS** calls: it registers once with a pre-shared
registration token, then heartbeats every 10 s and long-polls for one job at a time. A watchdog fails
the jobs of an agent that stops heartbeating. Targets open no inbound ports, and the
server stores no login for them.

**How to use it.** Create a registration token (**Tokens**, or `POST /api/regtokens`) scoped to a
pool, then install an agent. The install script does a **self-contained** install in the folder you
run it from — the binary, `_work` and config all live there — and names the service
`minzo.<pool>.<name>`, so **several agents run on one host**: put the script in another folder for
another agent.

```sh
# Linux, from the folder you want the agent in (or run with no arguments to be prompted):
sudo ./install-agent.sh https://ci.example.internal mz_xxx linux-pool [agent-name] [tags]
```

```powershell
# Windows, elevated PowerShell (or no parameters to be prompted):
.\install-agent.ps1 -Url https://ci.example.internal -Token mz_xxx -Pool windows
```

**Tags.** An agent's tags come from its registration (`configure --tags a,b`, the fifth argument of
`install-agent.sh`, or `-Tags` of `install-agent.ps1`; both scripts also ask when they prompt). A
deployment with `resourceType: pool` selects the pool's agents by them. The web UI shows them and
cannot change them.

With `--environment <project/env>` as well, the agent also joins that environment as a
`virtualMachine` resource with the same tags. Those can be edited there afterwards: Environments →
the environment → **Resources** → **Edit tags** (`environments.resources.edit`).

To change an agent's tags, register it again with the same pool and name. It keeps its id and history
and gets a new key; this spends one token use. A token marked **Only its own agents** must be the
one that registered this agent. From the agent's folder, as the user who installed it (not with
`sudo`: the service runs as that user and must be able to read the new key):

```sh
sudo systemctl stop minzo.<pool>.<name>
MZ_AGENT_CONFIG_DIR="$PWD" MINZO_TOKEN=mz_xxx ./minzo-client configure \
  --url https://ci.example.internal --pool <pool> --name <name> --work "$PWD/_work" \
  --tags web,api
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
control, required template, and an exclusive lock.

**How to use it.** Create an environment under **Environments**, add its checks, and reference it from
a deployment job. An agent can also join an environment as a `virtualMachine` resource with tags that
deployment jobs select by, and a whole pool can be one resource (`pool`).

See [docs/environments-and-approvals.md](docs/environments-and-approvals.md).

### Deployment strategies

**What it is.** How a deployment job rolls out across its targets: `runOnce` (all at once) or
`rolling` with `maxParallel: N` or `"x%"`.

**How it works.** Rolling deploys in batches and **halts on the first failed batch**, then runs the
`on.failure` rollback hook. Lifecycle hooks run in order: `preDeploy`, `deploy`, `routeTraffic`,
`postRouteTraffic`, and `on.failure` / `on.success`.

**How to use it.** Set `strategy:` on the deployment job. See
[docs/deployment-strategies.md](docs/deployment-strategies.md).

### Immutable artifacts

**What it is.** Build outputs stored once and never rewritten, so a historic build can be deployed
again without rebuilding it.

**How it works.** Artifacts go to S3-compatible storage through presigned URLs; the database row is
insert-only. Rerunning the deploy stage of a past run does not rebuild — it deploys the stored
package again, in the same run. Retention keeps recent and pinned runs
([retention leases](docs/artifacts-and-redeploy.md#retention-leases)).

**How to use it.** Publish with `ArtifactPublish@1`. To deploy a past build again, use **Rerun** on its
deploy stage (same run, new attempt); pin release runs you may go back to. See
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
items or the user's **Own**, held globally or per project. A user can hold several roles, and they add
up. A menu or screen shows only to a user with a role that holds that screen's `.view` permission.

**How it works.** Permissions are judged at global, project or any scope; the catalogue is fixed per
build and grants live in `role_grants`. The first global Admin is created once from a setup token at
`/signup`.

**How to use it.** Define roles under **User management > Roles**, assign them under **Users**,
globally or per project. See [docs/rbac.md](docs/rbac.md).

### Single sign-on and two-step sign-in

**What it is.** OpenID Connect providers (Entra ID, Keycloak, Okta, Google) and plain OAuth 2.0, with
group-to-role mapping; plus authenticator-app (TOTP) codes for local accounts.

**How it works.** Add a provider under **Organization preferences > Single sign-on**. Group mappings
apply at every sign-in; roles assigned by hand are never touched. Each user signs
in with SSO, a local password or both, as set on the Users page. TOTP adds a code step after the password, with 10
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
   docker run --rm -v "$PWD:/k" --user "$(id -u)" minzo-server:local backup keygen --out /k/backup.key
   # prints the public key; backup.key is the private key (mode 0600)
   ```
2. **Backups > Database backups > Destinations** — add an S3 bucket (not `MZ_S3_BUCKET`) or a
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

**Restore on a running server** (Backups > Database backups > Jobs > history row > **Restore**; needs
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
an admin turns it off in **Organization preferences › MCP**, and it then answers `404`. See [docs/api/mcp.md](docs/api/mcp.md).

### Safety (cross-cutting)

A heartbeat watchdog fails stale jobs; secrets are masked on the agent and again on the server;
`on.failure` hooks roll back; and agents reach the server over TLS. See [docs/security.md](docs/security.md).

## Tasks

A step calls a task by name and major version, `- task: Name@1`, with its settings under
`inputs`. The catalogue lists **161 tasks**, each with its own reference page. **91 of them run
today**, on the agent or in the server; using a task that has not shipped yet is a compile error,
"task not implemented yet".

| Category | Running today | Examples |
|---|---|---|
| Build | 19 | `DotNetCli@1`, `MsBuildRun@1`, `MavenBuild@1`, `GradleBuild@1`, `GoCli@1`, `Docker@1`, `ImageBuild@1`, `XcodeBuild@1`, `CodeQualityAnalyze@1` |
| Deploy | 18 | `IISSiteDeploy@1`, `KubectlRun@1`, `HelmRun@1`, `K8sManifest@1`, `SqlDacpacDeploy@1`, `CloudCli@1`, `HttpRequest@1`, `ManualApproval@1` |
| Package | 10 | `NuGetCli@1`, `NpmCli@1`, and feed sign-in for NuGet, npm, Maven, Gradle, pip, twine and Cargo |
| Test | 4 | `TestPlatformRun@1`, `TestResultsPublish@1`, `CoveragePublish@1`, `ImageStructureTest@1` |
| Tool | 11 | Installers for .NET, Node.js, Python, Java, Go, NuGet, Docker, Helm and kubectl |
| Utility | 29 | `BashScript@1`, `PowerShellScript@1`, `CommandLine@1`, `ArtifactPublish@1`, `PipelineCache@1`, `FileCopy@1`, `SecureFileDownload@1`, `Wait@1` |

Six of the deploy tasks log in to remote machines over SSH or PowerShell remoting. They run only
when an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

| To find | Read |
|---|---|
| Every task, its tier and status, and the YAML shorthands (`script`, `bash`, `pwsh`, `powershell`) | [docs/tasks/README.md](docs/tasks/README.md) |
| One task's inputs, outputs, demands and behavior | `docs/tasks/<Name>.md`, for example [docs/tasks/HttpRequest.md](docs/tasks/HttpRequest.md) |
| Which platform task replaces each task of another YAML pipeline service | [docs/migration/task-map.md](docs/migration/task-map.md) |
| Inputs renamed during that mapping | [docs/migration/input-renames.md](docs/migration/input-renames.md) |
| How to write your own task in Node, PowerShell or a native process | [docs/plugin-sdk.md](docs/plugin-sdk.md) |

## Configuration reference

The full list is in [docs/configuration.md](docs/configuration.md). These are the settings most
installs touch.

### Server (`deploy/server/.env`)

| Setting | Required | What it does |
|---|---|---|
| `MZ_DATABASE_URL` | Yes | PostgreSQL 16+ connection string. Connect directly or with session pooling, never transaction pooling. |
| `MZ_PUBLIC_URL` | Yes, for `serve` | The URL people and agents use, for example `https://ci.example.internal:8443`. |
| `MZ_MASTER_KEY` | Yes, for `serve` | Encrypts every stored secret. Back it up: it cannot be recovered. |
| `MZ_S3_BUCKET` | Yes, for `serve` | Bucket for artifacts and cache. |
| `MZ_S3_ENDPOINT` | No | S3-compatible endpoint. `http://objects:8333` is the built-in SeaweedFS. |
| `COMPOSE_PROFILES` | No | `local-db`, `local-s3`, both, or empty for an external database and store ([table](#1-choose-what-runs-compose_profiles)). |
| `MZ_ALLOW_REMOTE_LOGIN_TASKS` | No | `true` enables the SSH and WinRM tasks, which break the pull-only model. Off by default. |
| `MZ_GIT_POLL_WORKERS` | No | Concurrent git host polls per replica, 1 to 64. Default `4`. |

`docker-compose.yml` gives the server only the variables listed under its `environment:`. The last two
rows, and every other variable not listed there, have no effect from `.env` alone: add them under
`environment:` too, for example in a `docker-compose.override.yml`
([example](docs/configuration.md#environment-variables)).

### Agent (`minzo-client configure`)

| Flag | What it does |
|---|---|
| `--url` | Server URL. Must be `https://` unless `--insecure-dev` is set. |
| `--token`, `--token-file` | Registration token (`mz_…`). `MINZO_TOKEN` keeps it off the command line. |
| `--pool` | Pool to join. A token with **Auto-create** creates a missing pool. |
| `--name` | Agent name, unique in the pool. |
| `--work` | Work folder. Default: `_work` beside the executable. |
| `--capability key=value` | Extra capability that job `demands` match. Repeatable. |
| `--tags` | Tags by which deployments select this agent. |
| `--environment` | Join an environment as a deployment target of its own, with the same tags. |

### Pipeline concurrency (YAML)

| Key | Where | What it does |
|---|---|---|
| `dependsOn` | stage, job | Orders work. Jobs with no dependency between them run in parallel. |
| `strategy.parallel: N` | job | Runs N copies of the job, each on its own agent. |
| `strategy.matrix` | job | One copy per leg, each with its own variables, pool included. |
| `strategy.maxParallel` | job | The most legs or copies running at the same time. |
| `pool.demands` | job | Capabilities an agent must report to take the job. |
| `strategy.rolling.maxParallel` | deployment job | Batch size, as a count or `"x%"`. Halts on the first failed batch. |

Full syntax: [docs/yaml-reference.md](docs/yaml-reference.md).

## Limitations and trade-offs

- **You run the machines.** Minzo Dev does not provide hosted build VMs. Your agents' CPU, disk
  and network are your capacity. An autoscaling group can add agents
  ([tokens for an autoscaler](docs/agents.md#tokens-for-an-autoscaler)).
- **One job per agent at a time.** To run more jobs on one host, install more agents on it.
- **You operate the server.** PostgreSQL and the object store need backups. Database backups are
  built in; the object store and `MZ_MASTER_KEY` are not in them.
- **Migration is a one-time conversion, not a drop-in.** `minzo-migrate` converts file names,
  task names, variables and logging commands, and reports anything it cannot convert. Review the
  output before the first run.
- **Container jobs need Linux.** `container:` and `services:` run on Linux agents with the
  `docker` CLI.
- **Remote-login tasks are off by default.** SSH and WinRM tasks push into targets, which the
  pull model avoids. Turn them on with `MZ_ALLOW_REMOTE_LOGIN_TASKS=true` only where needed.
- **TLS is required.** Agents refuse `http://` except with `--insecure-dev` for local
  development.

## FAQ and troubleshooting

### Can I run multiple CI/CD jobs in parallel without paying for extra hosted agents?

Yes. Minzo Dev runs on your own machines and has no parallel-job license. Register one agent per
job you want to run at the same time. Jobs that do not depend on each other, matrix legs and
`parallel` copies then run together.

### How do I fix "No hosted parallelism has been purchased or granted"?

That error comes from a hosted CI service whose plan grants your organization no parallel job.
On that service, request the free grant or buy parallel jobs. Or run the pipeline on Minzo Dev on
your own agents, where there is no parallel-job quota.

### Do self-hosted agents need a paid parallel job slot here?

No. Every registered agent can run a job. The limit is the number of agents that are online,
free, and match the job's pool and demands.

### Is Minzo Dev a drop-in replacement for my existing YAML pipelines?

Close, but not drop-in. The YAML style, templates, expressions and deployment strategies are the
same. File names, task names, variables and logging commands use Minzo Dev's own names, so
convert each file once with `minzo-migrate` and fix what its report lists.
See [docs/migration/README.md](docs/migration/README.md).

### How many agents can I run on one server?

As many as the machine can carry. `install-agent.sh` and `install-agent.ps1` install a
self-contained agent in the folder you run them from, with its own service. Run the script in
another folder for another agent.

### Does the agent need inbound firewall ports?

No. The agent only makes outbound HTTPS calls to the server. Deployment targets open no ports, and
the server stores no login for them.

### Why is my job stuck in "Queued"?

Open the job on the run page. It says why it waits: the pool has no enabled or online agent, every
online agent is busy (and with which run), no idle agent meets the job's `demands`, or other jobs
are ahead in the queue. Add an agent to the pool, or remove the demand the agents lack.

### The agent says the server certificate is not trusted

The agent checks the server's TLS certificate. Add a self-signed or company CA certificate to the
machine's trust store ([docs/configuration.md#tls](docs/configuration.md#tls)).

### Is it free for commercial use?

Yes. Minzo Dev is licensed under Apache-2.0. You can run it, change it and use it at work.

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
database, plus `local-s3` when `MZ_S3_ENDPOINT=http://objects:8333`). A plain `./setup.sh <url>` runs
the server and PostgreSQL and expects an external bucket. To run everything on one host, also set
`MZ_S3_PUBLIC_ENDPOINT` (the address agents reach, port 8333) and `MZ_S3_ACCESS_KEY=ci`. For external PostgreSQL, create an empty 16+ database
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
# the MZ_S3_ values run the built-in object store; add --no-tls behind a reverse proxy
MZ_S3_ENDPOINT=http://objects:8333 MZ_S3_PUBLIC_ENDPOINT=http://ci.example.internal:8333 \
  MZ_S3_ACCESS_KEY=ci ./setup.sh https://ci.example.internal:8443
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

Use `exec`, not `run`. The token lasts 24 hours and works once; after the first claim, `/signup`
answers `404` and `setup-token` is refused — use forced recovery below instead. Without a browser:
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
  API tokens, keeps their other roles, and writes an `auth.bootstrap_admin` audit row. Any name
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

Component-level detail is in [docs/architecture.md](docs/architecture.md).

## Development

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

The server image builds with `docker build -t minzo-server:local deploy/server` (the Dockerfile builds
the web UI first). `minzo-migrate` is a separate module in `tools/migrate/`:

```sh
cd tools/migrate && go test ./... && go build -o minzo-migrate .
```

## Documentation

Every guide lives in [docs/](docs/). The task pages and the pipeline references are also served in the app, under **Guide**.

### Get started and operate

| Document | What it covers |
|---|---|
| [configuration.md](docs/configuration.md) | Server and agent commands, every environment variable, TLS, first-run setup, upgrades and limits |
| [agents.md](docs/agents.md) | Installing agents, pools, capabilities and demands, several agents per host, updates and rollback, the workspace layout |
| [git-hosts.md](docs/git-hosts.md) | Connecting GitHub, GitLab and other git hosts; webhooks, polling and status reporting |
| [backup-and-restore.md](docs/backup-and-restore.md) | Encrypted database backups, schedules, and restoring into a new or a running server |
| [notifications.md](docs/notifications.md) | Email, Slack, Teams, Discord, Google Chat, Telegram and webhook notifications |
| [sso.md](docs/sso.md) | OpenID Connect and OAuth 2.0 sign-in, group-to-role mapping, two-step sign-in |
| [rbac.md](docs/rbac.md) | Roles, the permission catalogue, and All or Own scope per project |
| [web-ui.md](docs/web-ui.md) | Every screen and menu, and the API call behind each one |
| [runbooks/](docs/runbooks/) | Step-by-step procedures: [approve a production release](docs/runbooks/approve-production-release.md), [go back to a previous build](docs/runbooks/redeploy-previous-build.md), [agent lost during a deployment](docs/runbooks/agent-lost-during-deployment.md), [rotate a registration token and an agent key](docs/runbooks/rotate-registration-token-and-agent-secret.md) |

### Write pipelines

| Document | What it covers |
|---|---|
| [yaml-reference.md](docs/yaml-reference.md) | The full pipeline YAML: triggers, stages, jobs, steps, deployment jobs, templates, matrix and parallel strategies, limits |
| [expressions.md](docs/expressions.md) | `${{ }}` compile-time, `$[ ]` runtime and `$(x)` macro expressions, and every function |
| [variables.md](docs/variables.md) | Predefined variables, variable groups, secrets and output variables |
| [templates.md](docs/templates.md) | Template libraries: versions, history, and syncing with a git repository |
| [logging-commands.md](docs/logging-commands.md) | `##mz[...]` commands that set variables and secrets, log issues, upload files and artifacts, and group log lines |
| [environments-and-approvals.md](docs/environments-and-approvals.md) | Environments, approval and branch checks, required templates and locks |
| [deployment-strategies.md](docs/deployment-strategies.md) | `runOnce` and `rolling` deployments, lifecycle hooks, and rollback on failure |
| [artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md) | Immutable artifacts, retention leases, and deploying an earlier build again |
| [tasks/README.md](docs/tasks/README.md) | The task catalogue, with one reference page per task ([Tasks](#tasks)) |
| [plugin-sdk.md](docs/plugin-sdk.md) | Building and importing your own tasks |
| [migration/README.md](docs/migration/README.md) | Converting existing pipeline YAML with `minzo-migrate`, with the [task map](docs/migration/task-map.md) and [input renames](docs/migration/input-renames.md) |

### APIs

| Document | What it covers |
|---|---|
| [api/rest.md](docs/api/rest.md) | The REST API: every route, its permission, request and response |
| [api/agent-protocol.md](docs/api/agent-protocol.md) | The agent-to-server protocol (v1): registration, heartbeat, claim, logs and artifacts |
| [api/mcp.md](docs/api/mcp.md) | The MCP endpoint for AI assistants, and how to connect one |

### Security and design

| Document | What it covers |
|---|---|
| [security.md](docs/security.md) | The threat model, secret masking, the audit log hash chain, and remote-login tasks |
| [architecture.md](docs/architecture.md) | Components, data flow and storage |
| [flowcharts.md](docs/flowcharts.md), [flowcharts-detailed.md](docs/flowcharts-detailed.md) | The main flows as diagrams, from the big picture down to each state machine ([diagrams/](docs/diagrams/) holds the images) |
| [TRADEMARKS.md](docs/TRADEMARKS.md) | Naming rules and the trademark statement |

### Examples

| Example | Shows |
|---|---|
| [hello-world](examples/hello-world/pipeline.yml) | The smallest pipeline |
| [library-ci](examples/library-ci/pipeline.yml) | Matrix jobs, job dependencies and output variables |
| [dotnet-iis-app](examples/dotnet-iis-app/pipeline.yml) | A thin app pipeline that `extends` a template, with a rolling IIS deployment behind an approval |
| [templates-repo](examples/templates-repo/) | A central template repository |
| [docker-api-app](examples/docker-api-app/pipeline.yml) | A Linux Docker fleet |
| [nightly-db-maintenance](examples/nightly-db-maintenance/pipeline.yml) | Agentless jobs on a schedule |
| [plugins/webhook-notify](examples/plugins/webhook-notify/) | A plugin task |
| [environment-checks](examples/environment-checks/production.json) | An environment's check list |

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). Product names used for
interoperability belong to their owners; see [docs/TRADEMARKS.md](docs/TRADEMARKS.md).

## Contributing

Issues and pull requests are welcome. Before you send code:

- Follow the naming rules in [docs/TRADEMARKS.md](docs/TRADEMARKS.md). The brand lint test enforces
  them.
- Put an SPDX header (`SPDX-License-Identifier: Apache-2.0`) on every source file.
- Use only dependencies under Apache-2.0, MIT, BSD or ISC licenses.
