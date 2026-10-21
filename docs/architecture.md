# Architecture

> Status: design specification (Phase A). Not implemented yet.

This page describes how the platform is built: requirements, components, the end-to-end flow
of a run, storage, trade-offs, and behaviour under load and failure. It is for engineers who
build, review or operate the platform. Individual decisions are recorded in [docs/adr/](adr/).

## 1. Context and goals

Teams want to run CI/CD on their own infrastructure, with pipelines written in the stage / job /
step / deployment YAML style they already know, and without giving a central tool login access to
every server.

Goals:

| # | Goal |
|---|---|
| G1 | No stored SSH keys or WinRM passwords. Targets open no inbound ports. Agents **pull** work over outbound HTTPS. |
| G2 | Pipelines as code. App repos stay thin and reference a central template repo, pinned to a ref or SHA. |
| G3 | Safe production releases: an approval gate that a YAML edit cannot remove, rolling deploys that halt on the first failed batch, rollback hooks. |
| G4 | Reproducible redeploys of immutable artifacts without rebuilding. |
| G5 | Auto-registration of agents from cloud-init or PowerShell user-data. |
| G6 | Apache-2.0, vendor-neutral names, small dependency set. |

Non-goals for v1: hosted agents, Kubernetes or canary deployments, Windows container jobs (open
item O6), cloud-vendor tasks. See [tech-debt.md](tech-debt.md) for the deliberate deferrals.

## 2. Functional requirements

| ID | Requirement | Detail in |
|---|---|---|
| FR1 | Trigger runs from push and PR webhooks (GitHub, GitLab, `ms-git-repos`, generic git), or by polling the git host when it cannot reach the server; from cron schedules, from other pipelines' completion, and manually with runtime parameters. | [yaml-reference.md](yaml-reference.md), [git-hosts.md](git-hosts.md#2-trigger-modes) |
| FR2 | Compile `pipeline.yml` with templates (`template`, `extends`, `@alias`), typed parameters and `${{ }}` expressions into a stored Plan. | [yaml-reference.md](yaml-reference.md), [expressions.md](expressions.md) |
| FR3 | Schedule the stage and job DAG with conditions, matrix, parallel and output variables. | [expressions.md](expressions.md) |
| FR4 | Run deployment jobs against environment `virtualMachine` resources selected by tags, with `runOnce` and `rolling` strategies and lifecycle hooks. | [deployment-strategies.md](deployment-strategies.md) |
| FR5 | Enforce environment checks: branch control, required template, approval ("Pending Approval"), exclusive lock. | [environments-and-approvals.md](environments-and-approvals.md) |
| FR6 | RBAC with Admin, Release Manager, Developer and Viewer roles, global or per project; audit log. | [rbac.md](rbac.md) |
| FR7 | Agents register with a token, join a pool and optionally environments, send heartbeats, claim one job at a time. | [agents.md](agents.md), [api/agent-protocol.md](api/agent-protocol.md) |
| FR8 | Publish and download immutable artifacts; redeploy a historic run without building or checking out app source. | [artifacts-and-redeploy.md](artifacts-and-redeploy.md) |
| FR9 | Store secrets encrypted; mask them in logs on the agent and again on the server. | [security.md](security.md) |
| FR10 | Native task catalogue plus plugin tasks (Node, PowerShell, native process). | [tasks/README.md](tasks/README.md), [plugin-sdk.md](plugin-sdk.md) |
| FR11 | Web UI with a dashboard, live logs, approvals inbox, environments, agents and admin screens. | [web-ui.md](web-ui.md), [roadmap.md](roadmap.md) (M14) |
| FR12 | Report each run's state to GitHub, GitLab and `ms-git-repos` as a commit or pull request status, so a run can be a required check before a merge. | [git-hosts.md](git-hosts.md#5-status-reporting) |

## 3. Non-functional requirements and assumptions

The numbers below are **assumptions** for v1 sizing, not measured results. Revisit them after the
first production quarter.

| Area | Target or assumption |
|---|---|
| Scale | Up to ~500 registered agents and ~200 concurrent dispatches. Single region. |
| Server footprint | One `ci-server` replica at 2 vCPU / 4 GB handles the target scale, plus a PostgreSQL instance and S3-compatible storage. |
| Replicas | Multiple `ci-server` replicas are supported. One replica is the scheduler leader through a PostgreSQL advisory lock ([ADR 0006](adr/0006-scheduler-leader-skip-locked.md)). |
| Availability | 99.5 % per month for the control plane (about 3.6 h of downtime). Running jobs tolerate short server outages (see §10). |
| Heartbeat | Agent heartbeat every 10 s. An agent is offline when its last heartbeat is older than 45 s (`CI_HEARTBEAT_TIMEOUT`). |
| Loss detection | The watchdog runs every 15 s, so an agent is declared lost between 45 s and 60 s after its last heartbeat. |
| Long-poll | `GET /jobs/next?wait=30`: the server holds the request up to 30 s. Agent back-off on errors: 1 s up to 60 s with jitter. |
| Dispatch pickup | p95 under 5 s from "queued" to "claimed" when an idle matching agent exists. The wake-up mechanism for held polls is TBD (M5). |
| Approval to running | p95 under 3 s after the deciding approval (`LISTEN/NOTIFY`, plus a 2 s scheduler tick as a fallback). |
| Live logs | Under 3 s from agent stdout to the browser (agent batches every 1 s or 200 lines; SSE to the UI). |
| Durability | PostgreSQL with point-in-time recovery: RPO 5 min, RTO 1 h (operator responsibility). Object storage with bucket versioning and object lock recommended. |
| Security | TLS on every connection. Secrets encrypted at rest (AES-256-GCM). See [security.md](security.md). |
| Portability | Static Go binaries for linux and windows. Agent runs as a systemd unit or a Windows service. |

### Capacity estimate (target scale)

| Flow | Estimate | Note |
|---|---|---|
| Heartbeats | 500 agents / 10 s = **50 req/s** | One `UPDATE agents` each. |
| Idle long-polls | Up to **500 open requests**, about 17 req/s of re-polls | Cheap in Go (one goroutine each). |
| Log batches | Up to **200 req/s** (200 busy dispatches, one batch per second) | |
| Log rows | Assume 20 lines/s per busy job: **4,000 rows/s** peak | Batched inserts. |
| Log volume | Assume 2,000 dispatches/day x 5,000 lines x ~150 bytes (row + index): **~1.5 GB/day**, ~45 GB at 30-day retention | Main reason logs move to object storage later ([tech-debt.md](tech-debt.md)). |
| Git proxy | Every checkout streams a pack through the server | Largest server bandwidth consumer. Shallow `fetchDepth` reduces it. |
| Artifacts | Not through the server | Agents upload and download with presigned URLs. |

## 4. Constraints

- Go server and Go agent; PostgreSQL; S3-compatible object storage.
- Go dependencies limited to `gopkg.in/yaml.v3`, `github.com/jackc/pgx/v5`,
  `github.com/aws/aws-sdk-go-v2/{config,service/s3}` (S3 protocol client only),
  `golang.org/x/crypto`, `golang.org/x/sys`. Everything else from the standard library.
- Allowed dependency licenses: Apache-2.0, MIT, BSD, ISC.
- No inbound connections to agents. No credentials for targets on the server.
- No third-party CI brand names in code, YAML, docs or UI ([TRADEMARKS.md](TRADEMARKS.md)).
- The React SPA is embedded in the server binary (`go:embed`).
- Container jobs run on Linux agents only in v1.
- One job at a time per agent.

## 5. Component diagram

```
 Git host (GitHub | GitLab | ms-git-repos | generic)
   │ push / PR webhook  (HMAC / token verified per connection)
   │                                                          ▲ poll refs, PRs  ▲ post status
   ▼                                                          │ (outbound)      │ (outbound)
┌──────────────────────────────── ci-server (Go) ─────────────┴─────────────────┴────────┐
│ [webhook] ─┬─► trigger_events (dedup) ─► trigger/pr/repo-trigger filter ─► [compiler]  │
│ [poller] ──┘   poll / both connections · any replica claims due repos (SKIP LOCKED)    │
│   fetch pipeline.yml @sha (git mirror) ─► pin every resources.repositories to a SHA    │
│   ─► expand templates (@alias, extends, typed params, if/elseif/else/each/insert)      │
│   ─► ${{ }} ─► validate (schema + task registry) ─► Plan JSON (stored on run)          │
│ [rbac] middleware on /api/* (session cookie | API token)                               │
│ [scheduler] leader via pg_try_advisory_lock(1):                                        │
│   stage DAG + condition ─► [checks] branch-control ▸ required-template ▸ APPROVAL      │
│   ("Pending Approval") ▸ exclusive-lock ─► [expander] job | matrix | parallel |        │
│   deployment runOnce | rolling(maxParallel) ─► dispatches (per agent / per batch)      │
│ [agent api] register · heartbeat · long-poll claim · timeline · logs · vars ·          │
│             artifacts presign · task bundles · externals · git smart-HTTP proxy        │
│ [watchdog] heartbeat loss ⇒ AgentLost ⇒ rolling halt · timeouts · approval expiry      │
│ [artifacts] S3-compatible presigned PUT/GET (server-held creds/IAM role)               │
│ [secrets] AES-256-GCM at rest · second-pass log scrub   [cron] schedules               │
│ [status reporter] run state ─► git_status_outbox ─► any replica claims (SKIP LOCKED)   │
│   ─► post ci/<statusName> to the host · retry with backoff                             │
│ [web] React SPA (go:embed) + SSE live logs                                             │
└───────────────┬───────────────────────────────────────────────────────▲────────────────┘
                ▼ PostgreSQL                                              │ HTTPS, outbound only
                                     ci-agent (systemd unit / Windows service)
                                     register ─► heartbeat 10s ─► long-poll 30s ─► job:
                                     checkout (git via proxy) · tasks (native/node/pwsh/process)
                                     · docker container jobs · ##ci parser · mask · log batches
```

## 6. Component responsibilities

**Server (`internal/server/`)**

| Component | Package | Responsibility | Runs on |
|---|---|---|---|
| Webhook receiver | `gitprovider` | Verify signature per connection (constant-time compare, 10 min delivery-id replay window); normalize push and PR events per kind; record each change in `trigger_events` ([dedup](git-hosts.md#4-deduplication)). | every replica |
| Trigger poller | `gitprovider` | For `poll` and `both` connections: claim due repositories (`FOR UPDATE SKIP LOCKED` plus a lease), list refs with `git ls-remote` and open pull requests through the host API, and record each change in `trigger_events`. See [git-hosts.md](git-hosts.md#3-polling). | every replica |
| Status reporter | `gitprovider` | Claim due `git_status_outbox` rows (`FOR UPDATE SKIP LOCKED` plus a lease), post the newest state as `ci/<statusName>`, retry with backoff. See [git-hosts.md](git-hosts.md#54-delivery-through-an-outbox). | every replica |
| Git mirror cache | `gitprovider` | Bare mirrors via the git CLI (`clone --mirror`, `fetch`, `rev-parse`, `show`) in `CI_GIT_CACHE_DIR`. | every replica |
| Compiler | `compiler`, `internal/pipeline/*` | Trigger matching; fetch YAML at a SHA; pin repository resources; expand templates; evaluate `${{ }}`; normalize shorthands to tasks; validate; emit Plan JSON and `templates_used`. | every replica |
| Auth and RBAC | `auth`, `rbac` | argon2id passwords, sessions, API tokens, `bootstrap-admin`; `rbac.Require(perm)` on every `/api/*` route; audit log. | every replica |
| REST API and SSE | `api` | UI and script API; live log stream. See [api/rest.md](api/rest.md). | every replica |
| Scheduler | `scheduler` | Stage and job DAG, conditions, matrix/parallel expansion, rolling engine, outputs, `lockBehavior`, cancel cascade. | leader only |
| Checks | `checks` | `branch_control`, `required_template`, `approval`, `exclusive_lock`, in the environment's configured order. | leader only |
| Dispatcher | `dispatcher` | Claim query (`FOR UPDATE SKIP LOCKED`) and demand matching for `jobs/next`. | every replica |
| Agent API | `api` | `/api/agent/v1`: register, heartbeat, poll, timeline, logs, variables, complete, presign, task bundles, externals. See [api/agent-protocol.md](api/agent-protocol.md). | every replica |
| Git proxy | `gitproxy` | `git http-backend` through `net/http/cgi`; job-token auth; serves `upload-pack` only, only for SHAs pinned in the run. | every replica |
| Watchdog | `watchdog` | Every 15 s: mark agents offline, fail their dispatches with `AgentLost`, enforce timeouts, expire approvals, revoke finished job tokens. | leader only |
| Artifacts | `artifacts` | Presign PUT/GET, verify on commit, insert-only rows. | every replica |
| Secrets | `secrets` | AES-256-GCM envelope; server-side log scrub before every `log_lines` insert. | every replica |
| Task registry | `tasks` | Built-in manifests and imported plugin bundles; `Name@Major` resolution. | every replica |
| Server tasks | `servertasks` | `ManualApproval@1`, `Wait@1`, `HttpRequest@1` for `pool: server` jobs. | leader only |
| Externals | `externals` | Serve MinGit (and node24 for post-v1 plugins) from `CI_EXTERNALS_DIR`. | every replica |
| Cron runner | `cronrunner` | Fire `schedules`. Assumed leader-only to avoid double firing; confirm in M6. | leader only |
| Web | `web` | Embedded React SPA. | every replica |

**Agent (`internal/agent/`)**

| Component | Package | Responsibility |
|---|---|---|
| Config and registration | `config`, `register` | `configure` flags, `agent.json` and `credentials.json`, re-registration. See [configuration.md](configuration.md). |
| Heartbeat | `heartbeat` | Every 10 s: report status and current dispatch; receive cancel list and drain flag. |
| Poll | `poll` | Long-poll `jobs/next`, back-off with jitter, one job at a time. |
| Capabilities | `capabilities` | Detect OS, architecture, tools; merge user capabilities. |
| Workspace | `workspace` | `_work/<pipelineId>/` layout and `workspace.clean`. |
| Executor | `executor` | Step loop: `enabled`, condition, macros, env, task, timeouts, retries, `continueOnError`, cancel. |
| Tasks | `tasks` | Native task implementations; node, pwsh and process handler runners. |
| Container | `container` | Docker network, service containers, job container, `docker exec`. |
| Logging commands | `logcmd` | `##ci[...]` parser and `##[group]` formatting. See [logging-commands.md](logging-commands.md). |
| Masker | `internal/mask` | Aho-Corasick over secret values and their base64 and URL-encoded forms. |
| Git | `git` | Checkout through the server proxy with the job token. |

## 7. End-to-end data flow

1. **Webhook.** A developer pushes. The git host calls `POST /api/hooks/{connectionId}`. The
   server verifies the signature with the connection's secret and rejects replays. On a `poll` or
   `both` connection, the poller finds the push on its next poll instead
   ([git-hosts.md](git-hosts.md#3-polling)). Both paths record the change in `trigger_events`, so
   a change seen by both starts one run.
2. **Trigger match.** The compiler fetches the mirror, resolves the pushed ref to a SHA, reads
   `git show <sha>:<yaml_path>` and checks `trigger` (or `pr`) branch, path and tag filters. No
   match means no run.
3. **Template fetch.** Every `resources.repositories[]` entry is resolved through its connection,
   and its `ref` is pinned to a SHA on the server mirror.
4. **Compile.** Templates are expanded (`template`, `extends`, `@alias`, typed parameters,
   `if/elseif/else/each/insert`), `${{ }}` is evaluated, shorthands become tasks, and the result
   is validated (`file:line:col` diagnostics). The Plan JSON, pinned SHAs and `templates_used`
   are stored on a new `runs` row.
5. **RBAC.** Every UI or script call goes through `rbac.Require`: queueing needs `runs.queue`,
   approving needs `releases.approve`, redeploying needs `runs.redeploy`. Webhooks carry no
   session; the signature is their authentication.
6. **Stage selection.** The scheduler leader wakes on `NOTIFY` (or its 2 s tick), walks the stage
   DAG in topological order and evaluates each stage's `condition` (default `succeeded()`).
7. **Checks and approval.** For each environment the stage uses, checks run in order. An approval
   check sets the stage to `waiting_approval` ("Pending Approval") and creates an `approvals`
   row. A Release Manager or Admin approves; the scheduler gets a `NOTIFY`. The exclusive lock is
   taken last.
8. **Strategy expansion.** Jobs become dispatches: one per matrix leg or parallel slot, one for a
   deployment without resources, or one per target per batch for `runOnce` / `rolling`.
9. **Dispatch.** An idle agent's `GET /api/agent/v1/jobs/next?wait=30` claims a matching queued
   dispatch with `FOR UPDATE SKIP LOCKED` and receives a JobMessage with a short-lived job token.
10. **Execute and heartbeat.** The agent checks out through the git proxy, runs the steps, parses
    `##ci` commands, masks secrets, and posts timeline updates and log batches. Every 10 s it
    sends a heartbeat and receives cancel and drain instructions.
11. **Artifacts.** To publish, the agent asks for a presigned PUT, uploads straight to object
    storage, then calls `commit`; the server checks the object size and stores the sha256. To
    download, it gets a presigned GET and verifies the sha256.
12. **Completion.** The agent posts `complete` with the result and outputs. The server revokes the
    job token. The scheduler then starts the next rolling batch, runs `on.failure` / `on.success`
    hooks, moves to the next stage, releases the environment lock, and finally sets the run
    result.
13. **Status.** From queue to result, each state change of the run is written to
    `git_status_outbox` when its connection has `reportStatus` on. A status worker posts it to the
    host as `ci/<statusName>` ([git-hosts.md](git-hosts.md#5-status-reporting)). Posting never
    delays the run.

```mermaid
sequenceDiagram
    autonumber
    participant Dev as Developer
    participant Git as Git host
    participant API as ci-server API
    participant Mir as Git mirror
    participant DB as PostgreSQL
    participant Sch as Scheduler (leader)
    participant RM as Release Manager
    participant Ag as ci-agent
    participant S3 as Object storage

    Dev->>Git: git push
    Git->>API: POST /api/hooks/{connectionId}
    API->>API: verify signature and replay window
    API->>Mir: fetch, rev-parse, show pipeline.yml at SHA
    API->>Mir: pin repository resources to SHAs
    API->>API: expand templates, evaluate, validate
    API->>DB: insert run with Plan JSON
    DB-->>Sch: NOTIFY
    Sch->>DB: stage DAG, conditions, checks
    Sch->>DB: approvals row, stage waiting_approval
    RM->>API: POST /api/approvals/{id}/approve
    API->>API: releases.approve, approver list, self-approval rule
    API->>DB: decision, NOTIFY
    Sch->>DB: exclusive lock, insert dispatches for batch 1
    Ag->>API: GET /api/agent/v1/jobs/next?wait=30
    API->>DB: claim with FOR UPDATE SKIP LOCKED
    API-->>Ag: JobMessage and job token
    Ag->>API: git fetch through /git/{dispatchId}/{alias}.git
    loop every 10 s
        Ag->>API: POST /heartbeat
        API-->>Ag: cancel list, drain flag
    end
    Ag->>API: POST /dispatches/{id}/timeline and /logs
    Ag->>API: POST /artifacts/presign
    Ag->>S3: PUT or GET with presigned URL
    Ag->>API: POST /artifacts/commit
    Ag->>API: POST /dispatches/{id}/complete
    API->>DB: result, revoke job token, NOTIFY
    Sch->>DB: next batch, hooks or next stage
```

## 8. Storage choices

| Data | Store | Why |
|---|---|---|
| Users, roles, sessions, API tokens, audit log | PostgreSQL | Relational and transactional. |
| Runs, stages, jobs, dispatches (the work queue) | PostgreSQL | Claim and state change happen in one transaction (`SKIP LOCKED`); no message broker to run. |
| Plan JSON, pinned resources, parameters, outputs | PostgreSQL `jsonb` on the run | The stored Plan is the input for a redeploy. |
| Timeline and log lines | PostgreSQL (`timeline`, `log_lines`) | Simple to query and stream. Moves to object storage at scale ([tech-debt.md](tech-debt.md)). |
| Secret variables, connection auth | PostgreSQL `bytea`, AES-256-GCM | Master key from `CI_MASTER_KEY`. |
| Trigger events (`trigger_events`) | PostgreSQL | One row per recorded change, from the webhook receiver or the poller. Also the trigger work queue: claimed with `SKIP LOCKED` and a lease; a run is unique per event and pipeline ([git-hosts.md](git-hosts.md#4-deduplication)). |
| Last recorded refs and pull requests (`repo_refs`) | PostgreSQL | Webhooks and polls compare each sighting with it under a row lock, so a change seen by both is recorded once. |
| Poll schedule (`repo_poll_state`) | PostgreSQL | Any replica claims due repositories with `SKIP LOCKED` and a lease ([git-hosts.md](git-hosts.md#3-polling)). |
| Status outbox (`git_status_outbox`) | PostgreSQL | Run-state writes never wait on the host. Any replica posts with `SKIP LOCKED` and a lease ([git-hosts.md](git-hosts.md#54-delivery-through-an-outbox)). |
| Artifacts | S3-compatible object storage | Immutable; the `artifacts` row is insert-only (a trigger rejects update and delete). |
| Plugin task bundles | Object storage | `ci-server task import` stores the zip and inserts a `tasks` row. |
| `PipelineCache@1` entries | Object storage | Scoped by pipeline and branch. |
| Secure files | TBD (M11) | Table `secure_files` exists; content location not decided. |
| Git mirrors | Server local disk, `CI_GIT_CACHE_DIR` | The git CLI needs a filesystem. Per replica. |
| Externals (MinGit; node24 post-v1) | Server local disk, `CI_EXTERNALS_DIR` | Served to agents at startup. |
| Leader election and wake-ups | PostgreSQL advisory lock and `LISTEN/NOTIFY` | No extra coordinator. |
| Agent workspace | Agent local disk, `_work/` | See [configuration.md](configuration.md#agent-file-locations). |

## 9. Key trade-offs

| Decision | Alternative | Why | Cost |
|---|---|---|---|
| HTTPS long-poll pull ([0001](adr/0001-pull-model-long-poll.md)) | Push over SSH/WinRM; WebSocket stream | No inbound ports, no target credentials, passes HTTP proxies. | Up to one open request per idle agent; cancel signals wait for the next heartbeat (≤10 s). |
| PostgreSQL as the job queue | Separate message broker | One stateful system; claim plus state change are atomic. | DB carries queue load; a ceiling at very high dispatch rates. |
| Single scheduler leader ([0006](adr/0006-scheduler-leader-skip-locked.md)) | Sharded or lock-per-run schedulers on every replica | No double scheduling, simple reasoning. | Scheduler throughput bound to one process; failover gap. |
| Git creds on server, job-token proxy ([0002](adr/0002-git-creds-job-token-proxy.md)) | Give agents git tokens or deploy keys | No git credentials on agents; real `.git` on agents. | Server is in the data path for every checkout; mirror disk per replica. |
| Presigned object storage URLs ([0003](adr/0003-presigned-object-storage-urls.md)) | Stream artifacts through the server | Agents hold no cloud keys; server bandwidth stays low. | Agents need egress to the storage endpoint; single PUT limits artifacts to 5 GB. |
| Checks on environments ([0004](adr/0004-checks-on-environments.md)) | Approvals declared in YAML | A YAML edit cannot remove a gate. | Gates are not visible in code review; need admin UI and API. |
| Redeploy as a server-side plan rewrite ([0005](adr/0005-redeploy-guard-plan-rewrite.md)) | YAML conditions on `Build.IsRedeploy` | Templates cannot bypass it. | Depends on the stored Plan and on pinned template SHAs still existing (O3). |
| Native task catalogue and own SDK ([0007](adr/0007-native-task-catalogue-plugin-sdk.md)) | Run a foreign task runtime | License-clean; no foreign contract. | Every task is written from scratch; smaller catalogue at launch. |
| All shorthands compile to tasks ([0008](adr/0008-shorthands-compile-to-tasks.md)) | Separate script execution path | One code path for conditions, retries, timeouts, env, logs. | Shorthand behaviour is bound to the task's inputs. |
| Server-side status reporting through an outbox ([0009](adr/0009-report-run-status-to-git-hosts.md)) | A pipeline step that posts the status | Covers queued, waiting, canceled and compile-failed states. No host token on agents. A slow host never delays a run. | The connection token needs status write access. Statuses lag run states by the worker poll and retries. |
| Polling as an opt-in trigger mode ([0010](adr/0010-poll-git-hosts-for-triggers.md)) | Webhooks only, behind a DMZ proxy or a relay | Runs start when the host cannot reach the server. `both` recovers lost webhooks. | Up to one interval of latency. Pushes within one interval start one run. Polls spend host API budget. |
| Logs in PostgreSQL | Log chunks in object storage | One store, simple SSE, simple masking. | Table growth, vacuum and backup size. |
| One job per agent | Multi-slot agents | Simple isolation; rolling targets map 1:1 to agents. | More agents needed for build throughput. |
| Master key from env var | KMS | No cloud dependency for v1. | Key lives in process env; manual rotation. |
| Session cookie auth | OIDC / SSO | Fewer moving parts for v1. | Separate user store. |
| SPA embedded in the server | Separate web deployment | One binary to ship. | UI releases are tied to server releases. |

## 10. Scale and reliability

### Horizontal server replicas

- Run N identical `ci-server` replicas behind a load balancer. Every replica serves the UI API,
  webhooks, the agent API (including held long-polls and claims), the git proxy and SSE. Every
  replica also runs the trigger poller and the status workers.
- Leader-only work: scheduler, checks, watchdog, server tasks, cron runner. The leader holds
  `pg_try_advisory_lock(1)`. Replicas that fail to take the lock retry periodically.
- The advisory lock is a **session** lock. The leader must hold it on a dedicated database
  connection outside the pgx pool's normal churn. A transaction-pooling connection pooler in
  front of PostgreSQL breaks session locks and `LISTEN`; connect the leader directly or use
  session pooling.
- The scheduler reads all state from the database on each tick. A new leader resumes from the
  database with no hand-over, so every scheduler step must be idempotent.
- Each replica keeps its own git mirror cache. What a replica does when a proxy request needs a
  pinned SHA it has not fetched yet is TBD (M6): fetch on demand, or route by dispatch.

### Claims with `SKIP LOCKED`

Any replica can answer `jobs/next`. Concurrent polls never block on, or double-claim, the same
row. Illustrative shape (the final query and demand matching land in M5):

```sql
select id
  from dispatches
 where pool_id = $1
   and status = 'queued'
   and (agent_id is null or agent_id = $2)   -- pinned dispatches go to their agent only
 order by id
 for update skip locked
 limit 1;
-- then, in the same transaction: set agent_id, claimed_at, timeout_at and the job token hash
```

The partial index `dispatches (pool_id, status) where status = 'queued'` keeps this cheap.

### Failure modes

| Failure | What happens | Recovery | Open gap |
|---|---|---|---|
| One server replica restarts | Its in-flight requests fail. Agents retry: polls back off 1–60 s with jitter, heartbeats keep trying, the running job keeps running, and log batches spill to disk. | Load balancer sends agents to another replica. If it was the leader, its DB session ends, the lock frees, another replica takes it. | — |
| All replicas or the DB down for more than 45 s | Agents keep running their current job and buffer logs. No new work is scheduled. | On return, agents resend heartbeats and buffered logs (log uploads are idempotent by `line_no`). | Every agent's `last_heartbeat_at` is stale at the same moment. The first watchdog pass could mark all agents offline and fail every running dispatch with `AgentLost`. A grace period after leader start-up is needed; TBD (M5), tracked in [tech-debt.md](tech-debt.md). |
| DB failover | Connections drop; open transactions roll back; the leader loses its lock and `LISTEN`. | Replicas reconnect; a leader is re-elected; the 2 s tick covers missed `NOTIFY`s. | Same stale-heartbeat risk if failover takes more than 45 s. |
| Agent lost (crash, network, power) | Offline 45–60 s after the last heartbeat. Its running dispatches fail with `AgentLost`; a rolling deployment halts. `on.failure` is queued for that agent and runs if it returns before `timeout_at`, otherwise it is `Skipped` with an issue. Queued dispatches pinned to the agent fail after 5 minutes. | Operator replaces or restarts the agent. | Non-deployment jobs are not re-queued automatically. |
| Object storage outage | Artifact publish and download steps fail (step `retryCountOnTaskFailure` applies). Uncached plugin task bundles cannot download. A redeploy cannot fetch its package and fails. | Re-run after recovery. No `artifacts` row exists for an upload that was never committed. | Cleanup of uploaded-but-uncommitted objects: TBD (M9). |
| Git host outage | Webhooks stop; polls fail; new runs cannot compile. Runs already compiled continue, because the proxy serves pinned SHAs from the mirror. | Git host redelivers, the next poll catches up, or the user queues manually ([git-hosts.md](git-hosts.md#9-failure-modes)). | `poll` and `both` modes recover missed changes on the next poll. In `webhook` mode a delivery that never arrives is still lost ([TD-21](tech-debt.md#register)). |
| Git host status API down or rejecting posts | Status posts fail. Runs continue; `git_status_outbox` rows stay due. | Status workers retry from the outbox; a rejected post records its error on the run and the connection ([git-hosts.md](git-hosts.md#54-delivery-through-an-outbox)). | Retries stop after 24 h. The host keeps the last delivered state, so a required check can stay pending. |
| Leader alive but stuck | Lock held, nothing scheduled. | Alert on scheduler tick age (§11); restart the replica. | — |

## 11. Monitoring and alerting to add

The platform has no metrics endpoint yet (see [tech-debt.md](tech-debt.md)). The exposition
format and endpoint are TBD. Suggested metrics:

| Metric | Type | Labels | Why |
|---|---|---|---|
| `ci_dispatch_queue_depth` | gauge | `pool` | Work waiting for agents. |
| `ci_dispatch_wait_seconds` | histogram | `pool` | Time from queued to claimed. |
| `ci_agents_online` | gauge | `pool` | Fleet health. |
| `ci_agent_lost_total` | counter | `pool` | Heartbeat losses. |
| `ci_agent_heartbeat_age_seconds` | histogram | — | Early warning before agents go offline. |
| `ci_approval_pending_age_seconds` | gauge | `environment` | Oldest approval waiting. |
| `ci_runs_total` | counter | `result`, `reason` | Throughput and failure rate. |
| `ci_run_duration_seconds` | histogram | `pipeline` | Pipeline performance. |
| `ci_scheduler_is_leader` | gauge | `replica` | Exactly one replica should report 1. |
| `ci_scheduler_last_tick_age_seconds` | gauge | — | Detects a stuck leader. |
| `ci_webhook_requests_total` | counter | `kind`, `outcome` | Includes signature failures and replays. |
| `ci_compile_errors_total` | counter | — | YAML and template errors. |
| `ci_log_lines_ingested_total` | counter | — | Log volume and DB growth. |
| `ci_git_mirror_fetch_seconds` | histogram | `connection` | Git host latency. |
| `ci_git_poll_lag_seconds` | gauge | `connection` | Polls falling behind their interval. |
| `ci_git_status_outbox_oldest_seconds` | gauge | — | Status posts stuck in the outbox. |
| `ci_gitproxy_bytes_total` | counter | — | Server bandwidth. |
| `ci_artifact_bytes_total` | counter | `op` | Storage traffic. |
| `ci_db_pool_in_use` | gauge | — | Connection pressure. |

Suggested alerts (thresholds are starting points):

| Alert | Condition | Severity |
|---|---|---|
| No scheduler leader | `sum(ci_scheduler_is_leader) == 0` for 1 min | page |
| Stuck scheduler | `ci_scheduler_last_tick_age_seconds > 30` | page |
| Queue backing up | `ci_dispatch_queue_depth > 50` and `ci_dispatch_wait_seconds` p95 > 5 min, for 10 min | ticket |
| Fleet shrinking | `ci_agents_online` drops by more than 20 % in 5 min | page |
| Approval waiting | `ci_approval_pending_age_seconds > 4h` | notify |
| Webhook signature failures | more than 10 in 5 min for one connection | ticket |
| Log growth | `log_lines` table larger than the planned budget | ticket |

The full set of polling and status reporting metrics (`ci_git_polls_total`,
`ci_trigger_events_total`, `ci_git_status_posts_total` and the two gauges above) and their alerts
is in [git-hosts.md](git-hosts.md#10-metrics-and-alerts).

## 12. What we would revisit as the system grows

- Move log storage from `log_lines` to compressed chunks in object storage, keeping only an index
  in PostgreSQL.
- Push channel (WebSocket or HTTP/2 stream) for instant cancel and dispatch, if long-poll latency
  or connection count becomes a problem.
- Partition the scheduler (for example by project) if one leader cannot keep up.
- Shared git mirror storage, or dispatch-affine routing, when replica count grows.
- Multipart artifact upload for packages above 5 GB.
- Multi-slot agents for build pools.
- KMS-backed master key and key rotation.
- OIDC / SSO login.
- Multi-region or HA object storage.
- Agent self-update.
- Windows container jobs (O6), Kubernetes and canary strategies.

## 13. Decision records

| ADR | Decision |
|---|---|
| [0001](adr/0001-pull-model-long-poll.md) | HTTPS long-poll pull model |
| [0002](adr/0002-git-creds-job-token-proxy.md) | Git credentials only on the server; agents use a job-token smart-HTTP proxy |
| [0003](adr/0003-presigned-object-storage-urls.md) | Object storage credentials only on the server; agents get presigned URLs |
| [0004](adr/0004-checks-on-environments.md) | Checks live on environments, never in YAML |
| [0005](adr/0005-redeploy-guard-plan-rewrite.md) | Redeploy guard is a server-side plan rewrite |
| [0006](adr/0006-scheduler-leader-skip-locked.md) | Single scheduler leader (advisory lock); claims via `SKIP LOCKED` |
| [0007](adr/0007-native-task-catalogue-plugin-sdk.md) | Native Go task catalogue and own plugin SDK |
| [0008](adr/0008-shorthands-compile-to-tasks.md) | All YAML shorthands compile to tasks |
| [0009](adr/0009-report-run-status-to-git-hosts.md) | The server reports run status to git hosts through an outbox |
| [0010](adr/0010-poll-git-hosts-for-triggers.md) | Poll git hosts for triggers when webhooks cannot reach the server |
| [0011](adr/0011-plan-format.md) | The Plan is versioned JSON with every default written out |
