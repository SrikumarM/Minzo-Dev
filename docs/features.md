# Features

Each section below is the high-level view: **what it is**, **how it works**, **how to use it**, and a
link to the deep documentation. Every command and setting is in
[Configuration](configuration.md), and every screen in [Web UI](web-ui.md).

## Pipelines as code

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

See [yaml-reference.md](yaml-reference.md), [expressions.md](expressions.md) and
[variables.md](variables.md).

## Pull agents and pools

**What it is.** `minzo-client` runs jobs on build machines and deployment targets (Linux, Windows,
macOS) and belongs to one named **pool**. A job with `pool: <name>` runs on any agent of that pool
whose capabilities satisfy its `demands`. A pool's **Settings** can limit it to some projects, and
keep the agents of an environment for that environment's deployments ([agents.md](agents.md)).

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
unchanged. See [agents.md](agents.md).

## Environments and approvals

**What it is.** An **environment** (such as `production`) is a named deployment target with its agent
resources, tags, deployment history, and the **checks** that guard it.

**How it works.** Checks live on the environment, never in the pipeline YAML, so a YAML edit cannot
remove a gate. An **approval** check holds the stage in **Pending Approval** until a Release Manager
or Admin approves it on the run page; self-approval is blocked by default. Other checks: branch
control, required template, and an exclusive lock.

**How to use it.** Create an environment under **Environments**, add its checks, and reference it from
a deployment job. An agent can also join an environment as a `virtualMachine` resource with tags that
deployment jobs select by, and a whole pool can be one resource (`pool`).

See [environments-and-approvals.md](environments-and-approvals.md).

## Deployment strategies

**What it is.** How a deployment job rolls out across its targets: `runOnce` (all at once) or
`rolling` with `maxParallel: N` or `"x%"`.

**How it works.** Rolling deploys in batches and **halts on the first failed batch**, then runs the
`on.failure` rollback hook. Lifecycle hooks run in order: `preDeploy`, `deploy`, `routeTraffic`,
`postRouteTraffic`, and `on.failure` / `on.success`.

**How to use it.** Set `strategy:` on the deployment job. See
[deployment-strategies.md](deployment-strategies.md).

## Immutable artifacts

**What it is.** Build outputs stored once and never rewritten, so a historic build can be deployed
again without rebuilding it.

**How it works.** Artifacts go to S3-compatible storage through presigned URLs; the database row is
insert-only. Rerunning the deploy stage of a past run does not rebuild — it deploys the stored
package again, in the same run. Retention keeps recent and pinned runs
([retention leases](artifacts-and-redeploy.md#retention-leases)).

**How to use it.** Publish with `ArtifactPublish@1`. To deploy a past build again, use **Rerun** on its
deploy stage (same run, new attempt); pin release runs you may go back to. See
[artifacts-and-redeploy.md](artifacts-and-redeploy.md).

## Tasks and the plugin SDK

**What it is.** A built-in catalogue of tasks (checkout, scripts, build/test/CLI tasks, installers,
Docker, deployment tasks) plus a plugin SDK to add your own in Node, PowerShell or a native process.

**How it works.** Tier-1 tasks are built into the agent. Plugin tasks ship as a bundle
(`task.yaml` + handler) imported with `minzo-server task import`; the agent fetches and caches the
bundle at run time. Tasks declare `demands` so the scheduler only sends them to capable agents.

**How to use it.** Reference a task as `- task: Name@version`. See
[tasks/README.md](tasks/README.md) and [plugin-sdk.md](plugin-sdk.md).

> **Remote-login tasks** (SSH/WinRM: `SshCommand@1`, `RemotePowerShell@1`, `IISRemoteDeploy@1`, …)
> break the pull-only model and are off until an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. See
> [security.md](security.md#remote-login-tasks).

## Container jobs

**What it is.** Running a job's steps inside containers on a Linux agent with Docker: `container:`,
`services:` and a per-step `target:`.

**How it works.** The compiler adds the demand `containerJobs`, which only a Linux agent with the
`docker` CLI reports. The agent creates a per-job network, pulls images, starts service and job
containers, and runs each step with `docker exec` as the agent's uid. Folders mount at the same
paths, so path variables mean the same inside and outside the container.

**How to use it.** Add `container:` to a job on a Docker-capable Linux pool. See
[agents.md](agents.md#container-jobs).

## Git hosts and triggers

**What it is.** Per-connection integration with GitHub, GitLab, `ms-git-repos` and generic git.

**How it works.** Each git connection has a trigger mode: `webhook`, `poll` or `both`. Git
credentials stay on the server; agents fetch through a **job-token proxy** and can only fetch SHAs
pinned at compile time. The server can also report run status back as a required check.

**How to use it.** Add a connection under **Connections** with its credentials and webhook secret,
then register the webhook `https://<public-url>/api/hooks/<connectionId>` on the host. See
[git-hosts.md](git-hosts.md).

## Role-based access control

**What it is.** Roles that admins define from a fixed permission catalogue. Each grant covers **All**
items or the user's **Own**, held globally or per project. A user can hold several roles, and they add
up. A menu or screen shows only to a user with a role that holds that screen's `.view` permission.

**How it works.** Permissions are judged at global, project or any scope; the catalogue is fixed per
build and grants live in `role_grants`. The first global Admin is created once from a setup token at
`/signup`.

**How to use it.** Define roles under **User management > Roles**, assign them under **Users**,
globally or per project. See [rbac.md](rbac.md).

## Single sign-on and two-step sign-in

**What it is.** OpenID Connect providers (Entra ID, Keycloak, Okta, Google) and plain OAuth 2.0, with
group-to-role mapping; plus authenticator-app (TOTP) codes for local accounts.

**How it works.** Add a provider under **Organization preferences > Single sign-on**. Group mappings
apply at every sign-in; roles assigned by hand are never touched. Each user signs
in with SSO, a local password or both, as set on the Users page. TOTP adds a code step after the password, with 10
single-use recovery codes.

**How to use it.** Register an app at the provider, paste the client ID/secret and the redirect URI
`<MZ_PUBLIC_URL>/api/auth/oidc/callback`, set scopes and group mappings. For TOTP, each user sets it
up under **My account > Two-step sign-in**. See [sso.md](sso.md).

## Notifications

**What it is.** Run, approval, deployment and agent events delivered to email, Slack, Microsoft Teams,
Discord, Google Chat, Telegram or any webhook — plus personal notifications for the runs you queue.

**How it works.** Each app gets its own message with status, branch, who queued the run, duration and
a link. URLs and bot tokens are encrypted and never shown again. Email needs the organization's SMTP
settings.

**How to use it.** Add channels under **Notifications** (per project) and set your personal ones under
**My account**. See [notifications.md](notifications.md).

## Database backup and restore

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

Full guide: [backup-and-restore.md](backup-and-restore.md).

## Retention, audit log, and the in-app Guide

**What it is.** Per-project retention of runs and logs, a tamper-evident audit log, and the task and
pipeline documentation inside the app.

**How it works.** Retention inherits from an organization default (**Housekeeping**) and prunes by age
and count, keeping pinned and recent runs. The audit log is a hash chain verified by
`minzo-server audit verify`, with CSV export. The **Guide** (book icon) serves every task's docs and
the pipeline references in-app.

**How to use it.** Set defaults under **Organization preferences > Housekeeping** and per-project
limits under **Retention**; read the audit log under **Audit log**. See
[security.md](security.md#audit-log-integrity).

## MCP endpoint for assistants

**What it is.** A Model Context Protocol endpoint (`POST /api/mcp`) so an assistant such as Claude Code
can read the server and queue, cancel or rerun work.

**How it works.** It takes an **API token** only (never a browser session) and is on by default;
an admin turns it off in **Organization preferences › MCP**, and it then answers `404`. See [api/mcp.md](api/mcp.md).

## Safety (cross-cutting)

A heartbeat watchdog fails stale jobs; secrets are masked on the agent and again on the server;
`on.failure` hooks roll back; and agents reach the server over TLS. See [security.md](security.md).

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
| Every task, its tier and status, and the YAML shorthands (`script`, `bash`, `pwsh`, `powershell`) | [tasks/README.md](tasks/README.md) |
| One task's inputs, outputs, demands and behavior | `docs/tasks/<Name>.md`, for example [tasks/HttpRequest.md](tasks/HttpRequest.md) |
| Which platform task replaces each task of another YAML pipeline service | [migration/task-map.md](migration/task-map.md) |
| Inputs renamed during that mapping | [migration/input-renames.md](migration/input-renames.md) |
| How to write your own task in Node, PowerShell or a native process | [plugin-sdk.md](plugin-sdk.md) |
