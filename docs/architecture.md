# Architecture

> Status: implemented in v1. Plugin tasks and container jobs are implemented after v1 (2026-10-29). Parts marked post-v1 (externals) and the
> metrics of section 11 are not built.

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
| FR6 | RBAC with roles that admins define as sets of All or Own grants (built-in: Admin, User, Viewer, Own; `release_manager` and `developer` seeded), global or per project; a sealed audit log. | [rbac.md](rbac.md) |
| FR7 | Agents register with a token, join a pool and optionally environments, send heartbeats, claim one job at a time. | [agents.md](agents.md), [api/agent-protocol.md](api/agent-protocol.md) |
| FR8 | Publish and download immutable artifacts; redeploy a historic run without building or checking out app source. | [artifacts-and-redeploy.md](artifacts-and-redeploy.md) |
| FR9 | Store secrets encrypted; mask them in logs on the agent (since M8) and again on the server (since M11). | [security.md](security.md) |
| FR10 | Native task catalogue; plugin tasks (Node, PowerShell, native process), built after v1 ([ADR 0029](adr/0029-plugin-tasks-import-and-agent-runtime.md)). | [tasks/README.md](tasks/README.md), [plugin-sdk.md](plugin-sdk.md) |
| FR11 | Web UI with a dashboard, live logs, approvals decided on the run page, environments, agents and admin screens. | [web-ui.md](web-ui.md), [roadmap.md](roadmap.md) (M14) |
| FR12 | Report each run's state to GitHub, GitLab and `ms-git-repos` as a commit or pull request status, so a run can be a required check before a merge. | [git-hosts.md](git-hosts.md#5-status-reporting) |

## 3. Non-functional requirements and assumptions

The numbers below are **assumptions** for v1 sizing, not measured results. Revisit them after the
first production quarter.

| Area | Target or assumption |
|---|---|
| Scale | Up to ~500 registered agents and ~200 concurrent dispatches. Single region. |
| Server footprint | One `minzo-server` replica at 2 vCPU / 4 GB handles the target scale, plus a PostgreSQL instance and S3-compatible storage. |
| Replicas | Multiple `minzo-server` replicas are supported. One replica is the scheduler leader through a PostgreSQL advisory lock ([ADR 0006](adr/0006-scheduler-leader-skip-locked.md)). |
| Availability | 99.5 % per month for the control plane (about 3.6 h of downtime). Running jobs tolerate short server outages (see §10). |
| Heartbeat | Agent heartbeat every 10 s. An agent is offline when its last heartbeat is older than 45 s (`CI_HEARTBEAT_TIMEOUT`). |
| Loss detection | The watchdog runs every 15 s, so an agent is declared lost between 45 s and 60 s after its last heartbeat, once the watchdog has run without a gap for one heartbeat timeout ([ADR 0013](adr/0013-agent-registration-claims-and-liveness.md)). |
| Long-poll | `GET /jobs/next?wait=30`: the server holds the request up to 30 s. Agent back-off on errors: 1 s up to 60 s with jitter. |
| Dispatch pickup | p95 under 5 s from "queued" to "claimed" when an idle matching agent exists. A database notification wakes held polls on every replica ([ADR 0013](adr/0013-agent-registration-claims-and-liveness.md)). |
| Approval to running | p95 under 3 s after the deciding approval: the 2 s scheduler tick acts on it ([TD-60](tech-debt.md#register)). |
| Live logs | Under 3 s from agent stdout to the browser (agent batches every 1 s or 200 lines; SSE to the UI). |
| Durability | PostgreSQL with point-in-time recovery: RPO 5 min, RTO 1 h (operator responsibility). Object storage with bucket versioning and object lock recommended. |
| Security | TLS on every connection. Secrets encrypted at rest (AES-256-GCM). See [security.md](security.md). |
| Portability | Static Go binaries for linux and windows. Agent runs as a systemd unit or a Windows service. |

### Capacity estimate (target scale)

| Flow | Estimate | Note |
|---|---|---|
| Heartbeats | 500 agents / 10 s = **50 req/s** | One `UPDATE agents` each. |
| Idle long-polls | Up to **500 open requests**, about 17 req/s of re-polls | Cheap in Go (one goroutine each). A held poll keeps no database connection. |
| Log batches | Up to **200 req/s** (200 busy dispatches, one batch per second) | |
| Log rows | Assume 20 lines/s per busy job: **4,000 rows/s** peak | Batched inserts. |
| Log volume | Assume 2,000 dispatches/day x 5,000 lines x ~150 bytes (row + index): **~1.5 GB/day**, ~45 GB at 30-day retention | Main reason logs move to object storage later ([tech-debt.md](tech-debt.md)). |
| Git proxy | Every checkout streams a pack through the server | Largest server bandwidth consumer. Shallow `fetchDepth` reduces it. |
| Artifacts | Not through the server | Agents upload and download with presigned URLs. |

## 4. Constraints

- Go server and Go agent; PostgreSQL; S3-compatible object storage.
- Direct Go dependencies limited to `go.yaml.in/yaml/v3`, `github.com/jackc/pgx/v5`,
  `github.com/aws/aws-sdk-go-v2/{config,service/s3}` (S3 protocol client only),
  `golang.org/x/crypto`, `golang.org/x/sys`, and `github.com/modelcontextprotocol/go-sdk` (the
  wire protocol of the MCP endpoint only). Everything else from the standard library. The modules
  these require are allowed with them. The MCP SDK is the one dependency that implements a server
  protocol rather than speaking to a store, and it adds seven modules; it is admitted because the
  protocol it carries changes faster than this project can track, and the endpoint is built so
  that one file replaces it ([ADR 0059](adr/0059-mcp-endpoint.md)).
- Allowed dependency licenses: Apache-2.0, MIT, BSD, ISC. A lint test checks every linked module
  and that `NOTICE` names it (`internal/lint/license_test.go`). npm packages follow the same rule
  (MIT, ISC, Apache-2.0, BSD-2-Clause or BSD-3-Clause), with two exceptions: a font package under
  `@fontsource-variable/` may carry OFL-1.1, and the build-only packages `lightningcss` and
  `lightningcss-*` may carry MPL-2.0 and `tslib` 0BSD, only while they stay build-only
  ([ADR 0024](adr/0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md)).
  `NOTICE` names every package bundled into the SPA (`internal/lint/npm_license_test.go`).
- No inbound connections to agents. No credentials for targets on the server.
- No third-party CI brand names in code, YAML, docs or UI ([TRADEMARKS.md](TRADEMARKS.md)).
- The React SPA is embedded in the server binary (`go:embed`).
- Container jobs run on Linux agents only (built after v1).
- One job at a time per agent.

## 5. Component diagram

```
 Git host (GitHub | GitLab | ms-git-repos | generic)
   │ push / PR webhook  (HMAC / token verified per connection)
   │                                                          ▲ poll refs, PRs  ▲ post status
   ▼                                                          │ (outbound)      │ (outbound)
┌──────────────────────────────── minzo-server (Go) ─────────────┴─────────────────┴────────┐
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
│             artifacts presign · cache · git smart-HTTP proxy                           │
│ [watchdog] heartbeat loss ⇒ AgentLost ⇒ rolling halt · timeouts · removed targets      │
│ [artifacts] S3-compatible presigned PUT/GET (server-held creds/IAM role)               │
│ [secrets] AES-256-GCM at rest · second-pass log scrub   [cron] schedules               │
│ [status reporter] run state ─► git_status_outbox ─► any replica claims (SKIP LOCKED)   │
│   ─► post minzo/<statusName> to the host · retry with backoff                          │
│ [web] React SPA (go:embed) + SSE live logs                                             │
└───────────────┬───────────────────────────────────────────────────────▲────────────────┘
                ▼ PostgreSQL                                              │ HTTPS, outbound only
                                     minzo-client (systemd unit / Windows service)
                                     register ─► heartbeat 10s ─► long-poll 30s ─► job:
                                     checkout (git via proxy) · tasks (native)
                                     · ##ci parser · mask · log batches
```

## 6. Component responsibilities

**Server (`internal/server/`)**

| Component | Package | Responsibility | Runs on |
|---|---|---|---|
| Webhook receiver | `api` (`hooks.go`), `gitprovider` | `POST /api/hooks/{connectionId}` since M6: verify the request per connection kind (constant-time compare; `gitlab` and `ms-git-repos` from the headers before the body is read), keep delivery ids for 10 min against replays, normalize push and PR events per kind, and record each change ([dedup](git-hosts.md#4-deduplication)). | every replica |
| Trigger poller | `gitprovider` | Since M6, for `poll` and `both` connections: claim due repositories (`FOR UPDATE SKIP LOCKED` plus a 2 min lease), list refs with `git ls-remote` and open pull requests through the host API, and record each change. `CI_GIT_POLL_WORKERS` loops per replica. See [git-hosts.md](git-hosts.md#3-polling). | every replica |
| Trigger queue worker and run creation | `runs` | Since M6: claim `trigger_events` rows (`FOR UPDATE SKIP LOCKED` plus a 2 min lease, 2 loops per replica, a 1 s poll and a local wake-up), match each event to pipelines with their trigger, PR, schedule and resource filters, keep each pipeline's default-branch rules, and create runs. Also creates manual runs for `POST …/queue`. Since M7 it also cancels a pull request's older runs (`pr.autoCancel`), writes the neutral pass, recomputes the commit's git status, and starts pipeline triggers from `run_finished` events. See [git-hosts.md](git-hosts.md#4-deduplication). | every replica |
| Status reporter | `gitprovider` | Since M7. Ownership: `Recompute` runs inside each transaction that changes a run's state, takes an advisory lock per commit and status name, computes the one status of the pipeline on the commit, and upserts its `git_status_outbox` row when the state or description changed. Delivery: two worker loops per replica claim one due row at a time (`FOR UPDATE SKIP LOCKED`, a 60 s lease), post it as `minzo/<statusName>` with a 20 s timeout, and retry with backoff. They look every second, and a recompute on the same replica wakes them. See [git-hosts.md](git-hosts.md#54-delivery-through-an-outbox). | every replica |
| Git mirror cache | `gitprovider` | Since M6: one bare repository per repository in `CI_GIT_CACHE_DIR`, made with `git init --bare` (`gc.auto=0`) and fetched on demand with `git fetch`; read with `ls-remote`, `cat-file`, `rev-parse`, `diff`, `merge-base`, `log` and `for-each-ref` ([ADR 0014](adr/0014-git-mirrors-proxy-and-trigger-queue.md)). | every replica |
| Compiler | `compiler`, `internal/pipeline/*` | Fetch YAML at a SHA through the mirror; pin repository resources; expand templates; evaluate `${{ }}`; normalize shorthands to tasks; validate; emit Plan JSON and `templates_used`. Trigger matching happens in `runs`. | every replica |
| Configuration | `config` | Read and check the `CI_` environment variables. | every replica |
| Store | `store`, `migrations/` | The pgx pool, every SQL statement, the audit writer, and the forward-only migrations runner (advisory lock 2). Tests get a fresh database per test from `store/storetest`. Migration `0013_attempts_leases_favourites_logs.sql` (M14e) holds the schema of stage attempts, retention pins, favourites, step kinds and inputs, and the dispatch header. | every replica |
| Auth and RBAC | `auth`, `rbac` | argon2id passwords, sessions, API tokens, the login rate limit's client address; the role matrix, `Principal.Can` and `rbac.Require` on every `/api/*` route. See [rbac.md](rbac.md) and [ADR 0012](adr/0012-sessions-tokens-and-route-permissions.md). | every replica |
| REST API and SSE | `api` | UI and script API, declared as one route table that the RBAC matrix test walks; live log stream. See [api/rest.md](api/rest.md). | every replica |
| Commands | `cli` | `minzo-server serve`, `migrate`, `bootstrap-admin` (advisory lock 3), `audit verify` and `version`; `serve` migrates, loads the role matrix, starts housekeeping, the wake-up listener, the leader election, the trigger poller, the trigger queue workers and the status workers, then listens; the git proxy sits on the same listener outside the API's gates. It also serves the agent binaries at `/download/` without sign-in, from `CI_AGENT_DIR`. | every replica |
| Leader | `leader` | Holds `pg_try_advisory_lock(1)` on a dedicated connection with `idle_session_timeout = 15s`, pings it every 5 s, retries every 5 s when another replica leads; runs the watchdog, since M6 the cron runner, since M7 the scheduler, log and artifact retention, and since M14b the audit sealer, only while leading. Each term starts them anew. | every replica competes |
| Scheduler | `scheduler` | Since M7: the reconcile loop (see [The reconcile loop](#the-reconcile-loop)). Carries each run from `queued` to one result: stage and job graph, server-side conditions and `$[ ]` values with their dependency contexts, variables and `counter()`, matrix and parallel copies with `maxParallel`, job messages, the deployment engine (targets, batches, the halt rule, outcome hooks), server jobs, the cancel cascade, fork authorization and the fork rules. Since M10 the stage gate: environment checks, approvals and their expiry, and exclusive locks; and `ManualApproval@1`. See [ADR 0015](adr/0015-scheduler-reconcile-deployments-and-status-outbox.md) and [ADR 0018](adr/0018-environment-checks-approvals-and-locks.md). | leader only |
| Checks | `checks` | Since M10: validates an environment's check list (`branch_control`, `required_template`, `approval`, `exclusive_lock`) for the checks routes, and evaluates `branch_control` and `required_template` for the scheduler's stage gate, which runs each environment's checks in their stored order. Pure, no database. | every replica (validation), leader (evaluation) |
| Dispatcher | `dispatcher` | Demand matching in Go, then the claim (`FOR UPDATE SKIP LOCKED`) for `jobs/next`; the wake-up hub, one `LISTEN ci_dispatch` connection per replica that wakes the polls held on a pool. See [ADR 0013](adr/0013-agent-registration-claims-and-liveness.md). | every replica |
| Agent API | `api` | `/api/agent/v1`, with its own route table and gate that accept only agent credentials: register, heartbeat, poll and complete since M5; timeline, logs and variables since M8; artifact presign, commit and resolve since M9; cache restore, save and commit since M12; task bundles since plugin tasks, after v1. Externals are post-v1. See [api/agent-protocol.md](api/agent-protocol.md). | every replica |
| Git proxy | `gitproxy` | Since M6: `git http-backend` through `net/http/cgi`; job-token auth; protocol v2 `fetch` only, only for SHAs pinned in the run; no ref listing. See [api/agent-protocol.md](api/agent-protocol.md#git-smart-http-proxy). | every replica |
| Watchdog | `watchdog` | Every 15 s: mark agents offline (after a grace of one heartbeat timeout following any gap), fail their dispatches with `AgentLost`, fail queued dispatches pinned to an agent offline for 5 min (outcome hooks excepted: they wait for their agent until their `wait_until`), request cancel past `timeout_at` and fail with `TimedOut` after the cancel grace. Since M7 it also fails queued lifecycle dispatches pinned to a disabled agent (`AgentDisabled`) and queued dispatches whose deployment target is no longer the pinned agent's resource (`TargetRemoved`); since M10 that step also fails a fork run's queued dispatch pinned to an agent the fork rule now bars. Failing a dispatch clears its job token. | leader only |
| Artifacts | `api`, `objects` | Since M9: presign PUT and GET through the S3 SDK, check the stored size on commit, insert-only rows, and resolve which run a download reads, with the project, fork and redeploy rules ([ADR 0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md)). | every replica |
| Artifact retention | `retention` | Since M9, at each leader term start and then daily: prune artifacts past `CI_ARTIFACT_RETENTION_DAYS` outside the keep set, which since M14e is the set of runs that hold a retention lease (one query, shared with the leases route, [artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-leases)), then delete the objects of pruned artifacts and of uploads never committed, from `object_deletions`. Since M12 the same pass deletes `PipelineCache@1` entries saved more than 7 days ago and queues their objects. | leader only |
| Run retention | `retention` | Since 2026-11-01 ([ADR 0037](adr/0037-retention-policy-and-pruner.md)), hourly: delete the finished runs a retention policy (global default, project, pipeline override) no longer keeps, through the run delete path, 20 runs to a transaction, then sweep the queued objects. Cache entries past `cacheDays` or beyond `cacheMaxMb` go in the artifact retention pass. | leader only |
| Cache | `api`, `store` | Since M12: `/cache/restore`, `/cache/save` and `/cache/commit` for `PipelineCache@1`, a `cache_entries` row per entry over an object under `cache/`, scoped by pipeline and branch, first save wins, refused for a fork run ([api/agent-protocol.md](api/agent-protocol.md#cache-restore-save-and-commit), [ADR 0020](adr/0020-tier1-tasks-connections-cache-and-server-http.md)). | every replica |
| Reruns | `store`, `api`, `scheduler` | Since M14e: `POST /api/runs/{id}/stages/{name}/rerun` supersedes a stage's rows and its jobs and inserts a new attempt in one transaction under the run's lock (`store.RerunStage`), and reopens the run. The scheduler, the status outbox, the locks and every list read only the current rows, so its reconcile loop is unchanged. See [ADR 0026](adr/0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md) and [environments-and-approvals.md](environments-and-approvals.md#reruns). | every replica |
| Starters | `starters` | Since M14e: the starter pipelines of the New pipeline wizard, embedded as `<id>.yml.txt` files with a JSON index and served read-only by `GET /api/starters`. It imports no server package and adds no dependency. | every replica |
| Redeploy | `runs` | Since M9: check the source run, rewrite its stored Plan, make sure pinned checkout commits are on the mirror, and create the run ([ADR 0005](adr/0005-redeploy-guard-plan-rewrite.md)). | every replica |
| Secrets | `secrets`, `mask` | AES-256-GCM sealing with `CI_MASTER_KEY`, bound to a purpose such as `connection.auth`, since M6. Since M11 the claim opens a job's secrets into its answer, and the agent routes mask every text an agent sends with `internal/mask` before it is stored. Since M12 the claim also opens the registry and generic connections a job's steps name into its answer (since the fourth Tier 2 batch the package-feed connections too, and since Tier 3 batch T3-2 the kubernetes connections), and both masking passes hide their tokens and passwords, and the credential values of a kubeconfig. | every replica |
| Task registry | `tasks` | Built-in manifests and `Name@Major` resolution; since plugin tasks (after v1) also the bundle and `task.yaml` checks, with `plugins` importing and the compiler resolving a name no built-in task has to the highest imported version. Since M12 it parses each input's `requiredWhen`, which the compiler enforces on literal values, and each manifest's `demands`, which the scheduler adds to the dispatches a pool routes. | every replica |
| Server tasks | `servertasks`, `scheduler` | Since M7: one step function the scheduler calls for each step of a `pool: server` job on every reconcile, with the step's stored progress and the database time. `Wait@1` runs; `ManualApproval@1` runs since M10, in the scheduler itself because it reads and writes approvals. Since M12 `HttpRequest@1` runs in the scheduler too: a reconcile hands each attempt, after its transaction commits, to a pool of 16 workers on the leader, which stores the result in `run_server_results` for a later reconcile to read. | leader only |
| Cron runner | `cronrunner` | Since M6, every 15 s on the database clock: queue one `schedule` event per schedule for each minute it matches since the last pass of this term (the current minute only on a term's first pass), keyed by pipeline, schedule and minute, so a new leader never fires a minute twice ([ADR 0014](adr/0014-git-mirrors-proxy-and-trigger-queue.md)). | leader only |
| Deployment history and rollback | `store`, `api` | After v1: the environment's current version per pipeline, its deployment timeline with approvers and artifacts, the history of one VM resource, and `POST /api/environments/{id}/rollback`, which redeploys an earlier successful deployment through the redeploy path and audits `environment.rollback`. All of it is read from `run_jobs`, `approvals` and `dispatches`, with no table of its own. See [ADR 0038](adr/0038-deployment-history.md) and [ADR 0039](adr/0039-environment-rollback.md). | every replica |
| Web | `web` | Embedded React SPA. | every replica |
| Notifications | `notify`, `store` | Since 2026-11-01 ([ADR 0036](adr/0036-notifications.md)): per-project email and webhook channels and subscriptions. The scheduler and the watchdog queue a delivery row for each matching subscription inside a savepoint of their own transaction (a failure is logged and never fails them). Two workers per replica claim due rows with `FOR UPDATE SKIP LOCKED` and a lease, read the run, approval or agent the row names, format the message (`teams`, `slack`, `json`, or mail through `net/smtp`), and retry with a 10 s to 10 min backoff, giving up at the 8th failure. Webhook URLs are sealed and never returned; the dialer refuses loopback and link-local addresses and redirects are not followed. | every replica (workers); the leader (queueing) |

Import direction of the M7 packages: `scheduler` imports `runs`, `gitprovider`, `servertasks`,
`store`, `tasks`, `checks`, `secrets` and the pipeline packages. `runs` and `gitprovider` never
import `scheduler` or `api`. `servertasks` imports no server package. Only `cli` imports
`scheduler`, so nothing can call into the leader's loop from a
request path. The run cancel, authorize and finish statements live in `store`, so `api`, `runs`
and `scheduler` share them without an import cycle.

**Agent (`internal/agent/`)**

| Component | Package | Responsibility |
|---|---|---|
| Config and registration | `agent`, `agent/cli` | `configure` flags, `agent.json`, `agent.key` and `env.json`, short-lived access tokens, re-registration and exit codes. See [configuration.md](configuration.md). |
| Heartbeat | `agent` | Every 10 s: report status and current dispatch, and capabilities until accepted; receive cancel list and drain flag. |
| Poll | `agent` | Long-poll `jobs/next` after the first accepted heartbeat, back-off with jitter, one job at a time; a `busy` heartbeat is accepted before a job starts. Stop signals: the first lets the job end, the second kills it. |
| Capabilities | `agent` | Detect name, OS, architecture, version, host name and tools on `PATH`, and bash through the script tasks' resolver; lay `--capability` values over them. |
| Service | `agent/service` | `service install` and `uninstall`: the systemd unit and the `minzo` user on Linux; the SCM service and the Event Log source on Windows. |
| Workspace | `agent/executor` | `_work/<pipelineId>/` layout, the `_temp`, `_tool` and `_spool` folders, and `workspace.clean`. |
| Executor | `agent/executor` | Step loop: condition, macros, env, task, timeouts, retries, `continueOnError`, cancel, stop and kill. Each step runs in a process group on Linux or a Job Object on Windows ([ADR 0016](adr/0016-agent-executor-spool-and-job-reports.md)). |
| Reports | `agent/executor` | Spools every masked line to `_spool/<dispatchId>.jsonl`; one uploader sends step records, secret variables and log batches with retries. |
| Tasks | `agent/executor` | Native script tasks (`CommandLine@1`, `BashScript@1`, `PowerShellScript@1`, `PythonRun@1`) since M8; `ArtifactPublish@1` and `ArtifactDownload@1` since M9; `SecureFileDownload@1` since M11. Since M12 the other Tier 1 tasks: the file and archive tasks, `ConfigTransform@1` with a Go XDT engine, `PipelineCache@1`, `Container@1` and `ComposeServices@1` over the `docker` CLI with a per-job docker config, `HttpRequest@1` through `internal/httptask`, and the IIS tasks over `appcmd` on Windows ([ADR 0020](adr/0020-tier1-tasks-connections-cache-and-server-http.md)). After v1, the node, pwsh, powershell and process handlers of plugin tasks, with the bundle cache and the embedded SDKs ([ADR 0029](adr/0029-plugin-tasks-import-and-agent-runtime.md)). |
| Container | `agent/executor` | Container jobs after v1: the `Initialize containers` step creates the job's network, writes registry logins into the job's docker config, starts health-checked services, then the job container and the step targets with the work, tools and task folders mounted at their own paths; process-starting steps run through `docker exec` with values passed by name; the job's end and the agent's start remove them ([ADR 0030](adr/0030-container-jobs-same-path-mounts.md)). |
| Logging commands | `agent/executor` | `##ci[...]` parser and `##[...]` formatting lines. See [logging-commands.md](logging-commands.md). |
| Masker | `mask` | One `strings.Replacer` over secret values and their base64 and URL-escaped forms, longest first; the server masks with the same package. |
| Git | `agent/executor` | Checkout through the server proxy, the job token passed to git in its environment. |

**Tools (`tools/`)**

| Component | Path | Responsibility |
|---|---|---|
| Migration converter | `tools/migrate/` | `minzo-migrate`, built after v1 (2026-10-29) as a separate Go module whose only dependency is the YAML library the server uses. Converts another CI product's pipeline YAML into `pipeline.yml` offline and marks what it cannot convert with TODO comments. Its task map is generated from [migration/](migration/README.md). The server and the agent never import it, so the engine knows only the platform's own names. |

## 7. End-to-end data flow

1. **Webhook.** A developer pushes. The git host calls `POST /api/hooks/{connectionId}`. The
   server verifies the signature with the connection's secret and rejects replays. On a `poll` or
   `both` connection, the poller finds the push on its next poll instead
   ([git-hosts.md](git-hosts.md#3-polling)). Both paths compare the change with `repo_refs` and
   queue it once in `trigger_events`, so a change seen by both starts one run.
2. **Trigger match.** A trigger queue worker on any replica claims the event, fetches the commit
   into the mirror, reads the pipeline file at that commit (`git cat-file`) and checks `trigger`
   (or `pr`) branch, path and tag filters. No match means no run. Schedules, repository triggers
   and pipeline triggers are read from the pipeline file on its default branch instead.
3. **Template fetch.** Every `resources.repositories[]` entry is resolved through its connection,
   and its `ref` is pinned to a SHA on the server mirror.
4. **Compile.** Templates are expanded (`template`, `extends`, `@alias`, typed parameters,
   `if/elseif/else/each/insert`), `${{ }}` is evaluated, shorthands become tasks, and the result
   is validated (`file:line:col` diagnostics). The Plan JSON, pinned SHAs and `templates_used`
   are stored on a new `runs` row.
5. **RBAC.** Every UI or script call goes through `rbac.Require`: queueing needs `runs.queue`,
   approving an environment approval needs `approvals.decide` (checked in the handler behind the
   `approvals.view` gate; a listed `ManualApproval@1` approver needs only `approvals.view`), redeploying needs `runs.redeploy`. Webhooks carry no
   session; the signature is their authentication.
6. **Stage selection.** The scheduler leader wakes on `NOTIFY ci_run` (or its 2 s tick), locks
   the run row, starts every stage whose dependencies are final and whose `condition` (default
   `succeeded()`) is true, and writes the result in one transaction
   ([The reconcile loop](#the-reconcile-loop)).
7. **Checks and approval.** For each environment the stage's deployment jobs name, checks run in
   their stored order. An approval check creates an `approvals` row and sets the stage to
   `waiting` with `waitingReason: approval` ("Pending Approval"). A user holding `approvals.decide` (by default a Release Manager or Admin)
   approves on the run page; the scheduler acts on it at its next 2 s tick. The exclusive lock is taken last, once
   every other check passed ([ADR 0018](adr/0018-environment-checks-approvals-and-locks.md)).
8. **Strategy expansion.** Jobs become dispatches: one per matrix leg or parallel slot, one for a
   deployment without resources, or one per target per batch for `runOnce` / `rolling`.
9. **Dispatch.** An idle agent's `GET /api/agent/v1/jobs/next?wait=30` claims a matching queued
   dispatch with `FOR UPDATE SKIP LOCKED` and receives a JobMessage with a short-lived job token.
10. **Execute and heartbeat.** The agent checks out through the git proxy, runs the steps, parses
    `##ci` commands, masks secrets, and posts timeline updates and log batches. Every 10 s it
    sends a heartbeat and receives cancel and drain instructions.
11. **Artifacts.** To publish, the agent asks for a presigned PUT, uploads straight to object
    storage, then calls `commit`; the server checks the object size and stores the sha256. To
    download, it first asks `resolve` which run and artifacts its inputs select, then gets a
    presigned GET per artifact and verifies the sha256 before it extracts.
12. **Completion.** The agent posts `complete` with the result and outputs. The server revokes the
    job token. The scheduler then starts the next rolling batch, runs `on.failure` / `on.success`
    hooks, moves to the next stage, releases the environment lock, and finally sets the run
    result.
13. **Status.** From queue to result, each state change of the run is written to
    `git_status_outbox` when its connection has `reportStatus` on. A status worker posts it to the
    host as `minzo/<statusName>` ([git-hosts.md](git-hosts.md#5-status-reporting)). Posting never
    delays the run.

```mermaid
sequenceDiagram
    autonumber
    participant Dev as Developer
    participant Git as Git host
    participant API as minzo-server API
    participant Mir as Git mirror
    participant DB as PostgreSQL
    participant Sch as Scheduler (leader)
    participant RM as Release Manager
    participant Ag as minzo-client
    participant S3 as Object storage

    Dev->>Git: git push
    Git->>API: POST /api/hooks/{connectionId}
    API->>API: verify signature and replay window
    API->>DB: compare with repo_refs, queue trigger event
    API->>Mir: queue worker fetches the SHA, reads pipeline.yml
    API->>Mir: pin repository resources to SHAs
    API->>API: expand templates, evaluate, validate
    API->>DB: insert run with Plan JSON
    DB-->>Sch: NOTIFY
    Sch->>DB: stage DAG, conditions, checks
    Sch->>DB: approvals row, stage waiting (approval)
    RM->>API: POST /api/approvals/{id}/approve
    API->>API: approvals.decide, approver list, self-approval rule
    API->>DB: decision
    Sch->>DB: 2 s tick: approval approved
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
    Ag->>API: POST /artifacts/resolve (download)
    Ag->>API: POST /artifacts/presign
    Ag->>S3: PUT or GET with presigned URL
    Ag->>API: POST /artifacts/commit (publish)
    Ag->>API: POST /dispatches/{id}/complete
    API->>DB: result, revoke job token, NOTIFY
    Sch->>DB: next batch, hooks or next stage
```

## 8. Storage choices

| Data | Store | Why |
|---|---|---|
| Users, roles, sessions, API tokens, audit log | PostgreSQL | Relational and transactional. |
| Runs, stages, jobs, dispatches (the work queue) | PostgreSQL (`runs`, `run_stages`, `run_jobs`, `dispatches`) | Claim and state change happen in one transaction (`SKIP LOCKED`); no message broker to run. Every stage and job instance has a row from the run's start, so the timeline needs no Plan replay. |
| `counter()` values (`pipeline_counters`, `run_counter_values`) | PostgreSQL | One counter per pipeline and prefix, and the value each run read, so every job of a run reads the same number. |
| Plan JSON, pinned resources, parameters, outputs | PostgreSQL `jsonb` on the run | The stored Plan is the input for a redeploy. |
| Timeline and log lines | PostgreSQL (`timeline`, `log_lines`) | Simple to query and stream. Moves to object storage at scale ([tech-debt.md](tech-debt.md)). |
| Secret variables, connection auth | PostgreSQL `bytea`, AES-256-GCM | Master key from `CI_MASTER_KEY`. |
| Trigger events (`trigger_events`) | PostgreSQL | One row per recorded change, from the webhook receiver or the poller, and one per refresh, check, schedule minute and finished run. Also the trigger work queue: claimed with `SKIP LOCKED` and a lease; no `LISTEN`, workers poll every 1 s and wake locally. A run is unique per event, pipeline and branch ([git-hosts.md](git-hosts.md#4-deduplication)). |
| Connections, repositories, pipelines | PostgreSQL | A repository row per connection and path; `auth` and the webhook secret are sealed. |
| Default-branch rules (`pipeline_rules`) | PostgreSQL | The schedules, repository triggers and pipeline triggers of each pipeline's file on its default branch, with the commit read and the last error ([git-hosts.md](git-hosts.md#rules-from-the-default-branch)). |
| Webhook delivery ids (`webhook_deliveries`) | PostgreSQL | Replay guard on every replica; rows older than 10 min are deleted. |
| Schedule state (`schedule_state`), run-name counters (`run_name_counters`) | PostgreSQL | The last commit and run per schedule and branch, for `always: false` and `batch: true`; the `$(Rev:r)` counter per pipeline and name. |
| Last recorded refs and pull requests (`repo_refs`) | PostgreSQL | Webhooks and polls compare each sighting with it under a row lock, so a change seen by both is recorded once. |
| Poll schedule (`repo_poll_state`) | PostgreSQL | Any replica claims due repositories with `SKIP LOCKED` and a lease ([git-hosts.md](git-hosts.md#3-polling)). |
| Status outbox (`git_status_outbox`), neutral passes (`pull_neutral_passes`) | PostgreSQL | Run-state writes never wait on the host. Any replica posts with `SKIP LOCKED` and a lease ([git-hosts.md](git-hosts.md#54-delivery-through-an-outbox)). |
| Artifacts | S3-compatible object storage, keyed `<project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz` for a folder and `<project>/<pipeline>/<runId>/<artifact>/<dispatchId>/<file name>` for a single file stored as it is; rows in PostgreSQL (`artifacts`, `object_deletions`) | Immutable; the `artifacts` row is insert-only: a trigger rejects every update and delete, except `admin_prune` setting `pruned_at` once. `object_deletions` lists the objects to delete once due. |
| Plugin task bundles | Object storage, keyed `tasks/<id>/<version>-<random>.zip`; rows in PostgreSQL (`plugin_tasks`, `plugin_task_names`) | Immutable: a version is imported once and never replaced or removed ([TD-218](tech-debt.md#register)). |
| `PipelineCache@1` entries | Object storage, keyed `cache/<pipelineId>/<sha256(scope\|key)>/<dispatchId>.tar.gz`; rows in PostgreSQL (`cache_entries`) | Scoped by pipeline and branch; the first save of a key wins; deleted 7 days after the save. |
| `pool: server` HTTP results (`run_server_results`) | PostgreSQL | One row per `HttpRequest@1` attempt: status, verdict and the masked message. |
| Secure files, variable groups | PostgreSQL | `secure_files.content` and `variable_groups.secrets` sealed with `CI_MASTER_KEY`; a secure file is at most 1 MiB ([TD-65](tech-debt.md#register)). |
| Git mirrors | Server local disk, `CI_GIT_CACHE_DIR` | The git CLI needs a filesystem. Per replica. |
| Leader election and wake-ups | PostgreSQL advisory lock and `LISTEN/NOTIFY` | No extra coordinator. |
| Agent workspace | Agent local disk, `_work/` | See [configuration.md](configuration.md#agent-file-locations). |

## 9. Key trade-offs

| Decision | Alternative | Why | Cost |
|---|---|---|---|
| HTTPS long-poll pull ([0001](adr/0001-pull-model-long-poll.md)) | Push over SSH/WinRM; WebSocket stream | No inbound ports, no target credentials, passes HTTP proxies. | Up to one open request per idle agent; cancel signals wait for the next heartbeat (≤10 s). |
| PostgreSQL as the job queue | Separate message broker | One stateful system; claim plus state change are atomic. | DB carries queue load; a ceiling at very high dispatch rates. |
| Single scheduler leader ([0006](adr/0006-scheduler-leader-skip-locked.md)) | Sharded or lock-per-run schedulers on every replica | No double scheduling, simple reasoning. | Scheduler throughput bound to one process; failover gap. |
| Git creds on server, job-token proxy ([0002](adr/0002-git-creds-job-token-proxy.md)) | Give agents git tokens or deploy keys | No checkout credentials on agents (a task's separate `connection:git` token excepted, T3-4); real `.git` on agents. | Server is in the data path for every checkout; mirror disk per replica. |
| Presigned object storage URLs ([0003](adr/0003-presigned-object-storage-urls.md)) | Stream artifacts through the server | Agents hold no cloud keys; server bandwidth stays low. | Agents need egress to the storage endpoint; single PUT limits artifacts to 5 GB. |
| Checks on environments ([0004](adr/0004-checks-on-environments.md)) | Approvals declared in YAML | A YAML edit cannot remove a gate. | Gates are not visible in code review; need admin UI and API. |
| Redeploy as a server-side plan rewrite ([0005](adr/0005-redeploy-guard-plan-rewrite.md)) | YAML conditions on `Build.IsRedeploy` | Templates cannot bypass it. | Depends on the stored Plan and on pinned template SHAs still existing on the git host or the mirror (O3, settled in M9: pinned-SHA checkout). |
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

- Run N identical `minzo-server` replicas behind a load balancer. Every replica serves the UI API,
  webhooks, the agent API (including held long-polls and claims), the git proxy and SSE. Every
  replica also runs the trigger poller, the trigger queue workers and, from M7, the status
  workers.
- Leader-only work: scheduler, checks, watchdog, server tasks, cron runner, log and artifact
  retention, audit sealer. The leader holds
  `pg_try_advisory_lock(1)`. Replicas that fail to take the lock retry every 5 s. The leader
  pings its connection every 5 s and gives up leadership when a ping fails. Its session sets
  `idle_session_timeout = '15s'`, so PostgreSQL ends a leader whose host died and frees the lock.
- The database's advisory lock keys are fixed: 1 for the scheduler leader, 2 for the migrations
  runner, 3 for `bootstrap-admin`, 4 for the audit sealer (a transaction lock)
  (`internal/server/store`). Nothing else may use them. Git status locks use the two-key space.
- The advisory lock is a **session** lock. The leader must hold it on a dedicated database
  connection outside the pgx pool's normal churn. A transaction-pooling connection pooler in
  front of PostgreSQL breaks session locks and `LISTEN`; connect the leader directly or use
  session pooling.
- Each replica also holds one `LISTEN ci_dispatch` connection outside the pool. A trigger on
  `dispatches` notifies it whenever a dispatch is queued, and it wakes the polls held on that
  pool. After a reconnect it wakes every held poll, because notifications sent while it was away
  are lost. It pings after 5 s without a notification, so a half-open connection is noticed.
- The scheduler reads all state from the database on each reconcile. A new leader resumes from
  the database with no hand-over, so every scheduler step is idempotent
  ([The reconcile loop](#the-reconcile-loop)).
- Each replica keeps its own git mirror cache. A replica that needs a pinned SHA it has not
  fetched yet fetches it from the host first; requests are not routed by dispatch
  ([ADR 0014](adr/0014-git-mirrors-proxy-and-trigger-queue.md)).

### The reconcile loop

The scheduler (since M7, [ADR 0015](adr/0015-scheduler-reconcile-deployments-and-status-outbox.md))
runs on the leader and reconciles one run at a time.

- **Wake-ups.** It holds one `LISTEN ci_run` connection of its own. Database triggers send the
  run id when a dispatch of the run finishes, whoever finished it (agent, watchdog or scheduler),
  when a run is created, when a cancel or a fork authorization is written, and when a user starts
  a manual stage. A row inserted already finished (a skipped batch) sends nothing.
- **Sweeps.** After each connect and reconnect, the first one of a leader term included, it
  reconciles every unfinished run, because notifications sent while it was away are lost. A
  lost connection is replaced after a back-off of 1 s doubling to 30 s; after 5 s without a
  notification it pings, so a half-open connection is noticed.
- **Tick.** Every 2 s it reconciles each unfinished run that does not wait for a person, and each
  run whose git status is stale, finished or not ([TD-47](tech-debt.md#register)). A run that
  waits for fork authorization or a manual stage has no timer; the authorize, stage-start and
  cancel triggers wake it. The tick is also what moves `Wait@1` steps, expires outcome hooks,
  and, since M10, acts on approval decisions, expires approvals and hands on freed locks: a run
  that waits for an approval or a lock stays on it ([TD-60](tech-debt.md#register)).
- **One reconcile** is one transaction: read the database clock, lock the run row `FOR UPDATE`,
  stop if the run is completed, read its stages, job instances and dispatches, decide the next
  actions with a pure function of those rows and the clock, and write them. It decides and
  writes again until nothing changes, up to 32 passes. When the run's status, its waiting reason
  or its first job start changed, it recomputes the git status inside a savepoint, then commits.
- **Idempotent writes.** Every action is decided from rows that exist: batch `k` exists once
  dispatches with `batch_no = k` exist. Queued dispatches are canceled or expired only
  `WHERE status = 'queued'`; running ones are only flagged for cancel. The scheduler never
  finishes a running dispatch. A unique index on (job instance, hook, target name) stops a repeated
  create, so two leaders that overlap for a moment create each dispatch once.
- **Other writers.** Cancel, authorize and stage start lock the run row, so they serialize with a
  reconcile. Agents and the watchdog write dispatch rows without the run lock; their finish
  notifies the run, and the next reconcile reads it.
- **Failures.** A failed reconcile is retried on the next wake or tick. It counts against the
  run, except for a canceled context, a deadlock, a serialization failure or a unique violation.
  A reconcile that commits resets the count. After 10 counted failures in a row the run completes
  `Failed` with the diagnostic `internal scheduler error: …`, its queued dispatches canceled and
  its running ones asked to stop. A status recompute that fails is rolled back to its savepoint,
  logged and marked stale on the run; it never fails the reconcile.

### Claims with `SKIP LOCKED`

Any replica can answer `jobs/next`. Concurrent polls never block on, or double-claim, the same
row. A claim matches first, then locks:

1. Read up to 100 of the pool's oldest queued dispatches that are unpinned or pinned to this
   agent, without locks, and match their demands in Go.
2. In one transaction, lock the agent row `FOR SHARE` (it must still hold the same secret and be
   enabled and online), then take the oldest match:

```sql
select id
  from dispatches
 where id = any($1)                                  -- the matched candidates
   and status = 'queued'
   and (pinned_agent_id is null or pinned_agent_id = $2)
   and (target_name is null                          -- a deployment target: still this agent's resource
        or exists (select 1 from environment_resources r
                    where r.id = environment_resource_id and r.agent_id = $2 for share))
   and (fork_environments is null                    -- a fork run's: the agent is in no other environment
        or not exists (select 1 from environment_resources f
                        where f.agent_id = $2 and not f.environment_id = any(fork_environments)))
 order by id
 limit 1
 for update skip locked;
-- then, in the same statement: set status running, agent_id, claimed_at, timeout_at and the
-- job token hash, and return the job message
```

The partial index `dispatches (pool_id, id) where status = 'queued'` keeps step 1 cheap. A unique
partial index allows one running dispatch per agent. The full query is in
[api/agent-protocol.md](api/agent-protocol.md#get-jobsnext-long-poll).

### Failure modes

| Failure | What happens | Recovery | Open gap |
|---|---|---|---|
| One server replica restarts | Its in-flight requests fail. Agents retry: polls back off 1–60 s with jitter, heartbeats keep trying, the running job keeps running, and its log lines wait in the agent's spool. | Load balancer sends agents to another replica. If it was the leader, its DB session ends, the lock frees, another replica takes it. | — |
| All replicas or the DB down for more than 45 s | Agents keep running their current job and buffer logs. No new work is scheduled. | On return, agents resend heartbeats and buffered logs (log uploads are idempotent by `line_no`). After any gap in its passes the watchdog marks no agent offline for one heartbeat timeout, so agents that kept running can report first ([ADR 0013](adr/0013-agent-registration-claims-and-liveness.md)). | A network partition between the agents and every replica, with the database still reachable, still marks the whole fleet offline once the grace ends ([TD-40](tech-debt.md#register)). |
| DB failover | Connections drop; open transactions roll back; the leader loses its lock and `LISTEN`. | Replicas reconnect; a leader is re-elected and its watchdog starts in grace; each wake-up listener reconnects and wakes every held poll; the 2 s tick covers missed scheduler `NOTIFY`s. | — |
| Agent lost (crash, network, power) | Offline 45–60 s after the last heartbeat. Its running dispatches fail with `AgentLost`; a rolling deployment halts. `on.failure` is queued for that agent and runs if it returns within one job timeout after the hook was queued, otherwise it is `Skipped` with an issue ([deployment-strategies.md](deployment-strategies.md#7-agent-lost-during-a-deployment)). Queued lifecycle dispatches pinned to the agent fail after 5 minutes. | Operator replaces or restarts the agent. | Non-deployment jobs are not re-queued automatically. |
| Object storage outage | Artifact publish and download steps fail (step `retryCountOnTaskFailure` applies). A redeploy cannot fetch its package and fails. | Re-run after recovery. No `artifacts` row exists for an upload that was never committed. A redeploy request still succeeds; its download steps fail until storage is back. | Objects of uploads never committed, and of pruned artifacts, are deleted by the leader's daily pass from `object_deletions`. A delete that fails stays due for the next pass. |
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
| `ci_audit_unsealed_oldest_seconds` | gauge | — | Age of the oldest audit row the sealer has not chained. Sealing runs about once a second on the leader, so a growing age means no leader or a failing seal pass ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)). |
| `ci_audit_verify_result` | gauge | `state` | 1 for the state of the last chain verify (`verified`, `broken`, `unchecked`), 0 for the others. |
| `ci_registrations_total` | counter | `token` | Agent registrations through each registration token; a leaked value shows as registrations above the autoscaler's rate. |
| `ci_access_denied_total` | counter | `reason` | Refused changes. `escalation` is a grant the caller does not hold; `last_admin` would leave no enabled global Admin ([rbac.md](rbac.md)). |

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
| Audit sealing stalled | `ci_audit_unsealed_oldest_seconds > 60` for 5 min | ticket |
| Audit chain broken | `ci_audit_verify_result{state="broken"} == 1` | page |
| Registration burst | `rate(ci_registrations_total[1h])` for one token above twice the autoscaler's usual hourly peak | ticket |
| Escalation or last-Admin refusal | any increase of `ci_access_denied_total{reason=~"escalation|last_admin"}` | notify |

The full set of polling and status reporting metrics (`ci_git_polls_total`,
`ci_trigger_events_total`, `ci_git_status_posts_total` and the two gauges above) and their alerts
is in [git-hosts.md](git-hosts.md#10-metrics-and-alerts).

Until the metrics exist, the access and audit signals can be read without them. `GET /api/audit/chain`
returns the state of the last verify, `unsealed` and `oldestUnsealedAt`. The audit log holds an
`access.denied` row for each refused change, with `data.reason` naming the rule (`escalation` and `last_admin` among them),
and an `agent.register` or `agent.reregister` row with `data.registrationTokenId` for each registration.
The server log has the hourly `audit head` line and an `agent registration refused` line for each
refused registration, with the name, pool and client address ([security.md](security.md)).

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
- Automatic unattended updates; dashboard-requested same-server updates are built ([ADR 0034](adr/0034-agent-self-update.md)).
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
| [0012](adr/0012-sessions-tokens-and-route-permissions.md) | Database sessions, hashed API tokens, and a route table that declares each route's permission |
| [0013](adr/0013-agent-registration-claims-and-liveness.md) | Scoped registration tokens, match-then-claim with `SKIP LOCKED`, `LISTEN/NOTIFY` wake-up, and a watchdog with a grace period |
| [0014](adr/0014-git-mirrors-proxy-and-trigger-queue.md) | Per-replica mirrors fetched on demand, a git proxy that serves only pinned commits, and one `trigger_events` queue that turns changes into runs |
| [0015](adr/0015-scheduler-reconcile-deployments-and-status-outbox.md) | The leader reconciles each run from its rows, deployments roll out as pinned dispatches, and statuses leave through an outbox |
| [0016](adr/0016-agent-executor-spool-and-job-reports.md) | The agent runs each step in a killable process tree, spools every masked line to disk, and reports through job-token routes |
| [0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md) | Artifacts are insert-only records of per-dispatch objects, downloads resolve on the server, and a redeploy is a new run of a rewritten stored Plan |
| [0018](adr/0018-environment-checks-approvals-and-locks.md) | Environment checks gate a stage inside the reconcile, approvals are records with their own decisions, and an environment lock is one row per holder |
| [0019](adr/0019-secrets-variable-groups-and-secure-files.md) | Library secrets are sealed per project, join a job's message only at claim, and every agent-sent text is masked again before it is stored |
| [0020](adr/0020-tier1-tasks-connections-cache-and-server-http.md) | Tier 1 tasks run as thin native runners, connections join a job at claim, caches are indexed rows, and server HTTP calls leave the scheduler transaction |
| [0021](adr/0021-web-ui-spa-embed-and-live-logs.md) | The web UI is a React SPA built with esbuild and embedded in the server, live logs stream over SSE from a per-stream database poll, and every other screen polls |
| [0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md) | Roles are user-defined sets of All or Own grants over a fixed catalogue, robots are never-expiring registration tokens, a leader-run sealer chains the audit log, and the server serves the Guide as block trees |
| [0023](adr/0023-e2e-harness-docs-drift-tests-and-shared-listener.md) | The end-to-end scenario runs on real containers with a Go driver, route and environment-variable docs are tested against the code, and one listen loop serves the scheduler and the dispatcher |
| [0024](adr/0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md) | The web UI builds with Vite and Tailwind CSS v4, icons come from lucide-react, two OFL-1.1 typefaces (Archivo and JetBrains Mono) ship with the bundle, and the licence lint treats shipped and build-only packages apart |
| [0025](adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md) | Names keep their case and are compared without it, pipeline folders are records, expired registration tokens can be renewed, one overlay layer places every menu and modal, and a guarded command seeds demo data |
| [0026](adr/0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md) | Reruns are new stage attempts inside the same run, retention leases name why a run is kept, job logs gain standard steps, folding groups and task inputs, and the New pipeline wizard is a page that lists repositories and never writes to one |
| [0029](adr/0029-plugin-tasks-import-and-agent-runtime.md) | Plugin tasks are imported as immutable bundles, pinned at compile and run by the agent with its own SDKs |
| [0030](adr/0030-container-jobs-same-path-mounts.md) | Container jobs run on Linux agents by demand, mount the agent's folders at their own paths, start in a server-added Initialize containers step, and pass every value to `docker` by name |
| [0031](adr/0031-global-template-libraries.md) | Template libraries are global like pools, apply to every project or to chosen ones, are judged on the global role, and show their files as an explorer tree |
| [0032](adr/0032-product-name-agenthall.md) | AgentHall is the product name and existing wire names remain compatible |
| [0033](adr/0033-agent-key-sign-in.md) | Agents use Ed25519 keys and short-lived access tokens |
| [0034](adr/0034-agent-self-update.md) | Administrators request checksum-verified, same-server agent updates from the dashboard |
| [0035](adr/0035-status-check-context-agenthall.md) | Git host status checks are posted as `agenthall/<statusName>` |
| [0036](adr/0036-notifications.md) | Project notifications by email and webhook, queued in the event's transaction and delivered by workers with retries |
| [0037](adr/0037-retention-policy-and-pruner.md) | A database-held retention policy (global, project, pipeline) drives a leader pruner that deletes runs through the run delete path, plus cache age and size limits |
| [0038](adr/0038-deployment-history.md) | Deployment history and the current version are derived at read time from run jobs, approvals, dispatches and artifacts |
| [0039](adr/0039-environment-rollback.md) | Rollback is a server-checked redeploy of an earlier successful deployment, audited as a rollback |
| [0040](adr/0040-pipeline-graph-layout.md) | The pipeline graph is a pure layered layout painted as HTML nodes over SVG lines, with no layout dependency |
| [0041](adr/0041-agent-downloads-page.md) | A Downloads page lists the agent packages the server holds; `/download/` serves a fixed allowlist |
| [0042](adr/0042-one-task-per-function.md) | One task per function: the older and compatibility tasks are removed, and a pipeline that names one is told the replacement |
| [0043](adr/0043-single-file-artifacts-stored-as-is.md) | A single file artifact is stored as it is under its own name; a folder stays a tar.gz; the shape is read from the object key |
| [0044](adr/0044-silent-webhook-connections-warn-and-suggest-poll.md) | A webhook-only connection that no host has called is flagged on the Connections screen, which suggests poll mode |
| [0045](adr/0045-user-preferences.md) | A user's preferences are one server-held JSON document, read and written only through `/api/me/preferences` |
| [0046](adr/0046-ui-refresh-full-width-skeletons-overview-widgets-audit-explorer.md) | The web UI fills the window, loads as skeletons, gets Overview figures and charts from existing routes, and an Audit explorer with details and CSV export |
| [0047](adr/0047-database-backup-and-restore.md) | The server backs up its database with `pg_dump`, encrypted to a per-job X25519 public key, to S3 destinations; restore runs from the CLI or the UI in maintenance mode |
| [0048](adr/0048-oidc-sso-and-totp-mfa.md) | Sign-in through OpenID Connect providers (code flow with PKCE, ID tokens verified with the standard library) and a TOTP second factor for local accounts, both built into the server |
| [0049](adr/0049-chat-notifications-and-backups-screen.md) | Notification channels of kind Slack, Teams, Discord, Google Chat and Telegram with each app's own message; personal channels that get the events of the runs a user queued through the same queue; one Database backups screen with an Overview of table sizes |
| [0050](adr/0050-local-backup-destinations.md) | A backup destination is an S3 bucket or a local folder under `CI_BACKUP_DIR`, reached through `os.Root` so no path or symlink leads out of it; a local backup sits on the database's host, so copy it off the host |
| [0051](adr/0051-two-step-resync-and-self-reset.md) | Two consecutive codes resync a drifted authenticator clock (a stored offset within 10 minutes, never accepting a used code), and My account resets two-step sign-in with the password and a code; the admin paths end sessions and refuse the caller's own factor |
| [0054](adr/0054-minzo-status-check-context.md) | Git host status checks are posted as `minzo/<statusName>`, with no alias for the former `agenthall/<statusName>` |
| [0055](adr/0055-minzo-backup-format.md) | Backup files are format 2, with every cryptographic input renamed to Minzo; the reader accepts format 1 and old key files, and an older server cannot read a format 2 backup |
| [0056](adr/0056-tokens-merge-robots.md) | Robots merge into registration tokens: one screen, one permission family, `own_agents_only` as a per-token flag, and a 365-day expiry on every migrated robot |
