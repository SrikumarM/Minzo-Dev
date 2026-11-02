# Roadmap

> Status: v1 is done (M1-M15, with M14b to M14e between M14 and M15). The [Post-v1](#post-v1-deferred-2026-10-21) items are not in v1.

This page lists the delivery phases of the platform: Phase A (the documentation set written first), then
milestones M1–M15 with their steps and acceptance criteria, the end-to-end acceptance scenario,
and the open decisions. It is for contributors planning work and reviewers checking that a
milestone is done.

## Working rules for every milestone

- Implementation started only after the Phase A documents and examples were reviewed and approved.
- Write the tests in the same change as the code. Review, then commit.
- One commit per milestone, pushed to `origin main`.
- The commit author address is settled (open item O5).
- Any deliberate shortcut gets a `shortcut:` code comment and a row in
  [tech-debt.md](tech-debt.md).

## Phase A: documentation and examples

Done. No Go, SPA or SQL code. The output is the design documents and example files.

| File | Content |
|---|---|
| `README.md` | Overview, quick start, documentation index |
| `LICENSE`, `NOTICE`, [TRADEMARKS.md](TRADEMARKS.md) | Licensing and naming rules |
| [architecture.md](architecture.md), [git-hosts.md](git-hosts.md), [adr/](adr/) 0001–0010 | Architecture and decisions |
| [yaml-reference.md](yaml-reference.md), [expressions.md](expressions.md), [variables.md](variables.md), [logging-commands.md](logging-commands.md) | Pipeline language |
| [deployment-strategies.md](deployment-strategies.md), [environments-and-approvals.md](environments-and-approvals.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md) | Deployments, gates, artifacts |
| [agents.md](agents.md), [rbac.md](rbac.md), [security.md](security.md), [configuration.md](configuration.md) | Operations and security |
| [tasks/README.md](tasks/README.md) and one page per Tier 1 task (20 pages), [plugin-sdk.md](plugin-sdk.md) | Tasks and plugins |
| [api/rest.md](api/rest.md), [api/agent-protocol.md](api/agent-protocol.md) | APIs |
| [migration/README.md](migration/README.md) | Migration tool (the only document that names the third-party format) |
| `roadmap.md`, [tech-debt.md](tech-debt.md) | This page, debt register |
| `examples/**`, `deploy/client/cloud-init.yaml`, `deploy/client/user-data.ps1`, `deploy/client/agenthall.service` | Example pipelines, templates, scripts, plugin, agent bootstrap |

**Checks**

1. Every `*.yml` / `*.yaml` file parses as YAML (a one-off check; no repo tooling is added).
2. A case-insensitive brand-word grep over everything except `docs/migration/`, `tools/migrate/`
   and `internal/server/gitprovider/kinds.go` returns 0 hits.
   `docs/TRADEMARKS.md` names no product, so it is checked too.
3. Cross-references hold: every task used in the examples has a page in `docs/tasks/`, every
   variable used is listed in [variables.md](variables.md), and every YAML key used is in
   [yaml-reference.md](yaml-reference.md).
4. One commit for Phase A.

**Accept when:** the checks pass and the reviewer approves the documents and examples.

## Milestones

### M1: Scaffold and licensing

1. Create `go.mod`, `cmd/agenthall-server`, `cmd/agenthall-client`, and a `Makefile` with `build`, `test`,
   `lint`, `cross`, `web`.
2. Add `LICENSE` (Apache-2.0), `NOTICE`, `docs/TRADEMARKS.md`, SPDX headers, and
   `internal/lint/brand_test.go`.
3. Add `deploy/docker-compose.yml` (PostgreSQL 16, S3-compatible storage, server).
4. Add the `docs/adr/0001…0010` records.

**Accept when:** `make test` passes and `make cross` builds the Windows and Linux agent binaries.

### M2: Expression engine (`internal/pipeline/expr`)

1. Lexer: literals, identifiers, `[` `]` `.` `,` `(` `)`, `*`.
2. Pratt parser to an AST.
3. Evaluator with a typed `Value` (string, number, bool, null, array, object, version).
4. Coercion rules.
5. All functions, then the status functions through a `StatusProvider` interface.
6. Macro expander for `$(x)`, leaving unknown macros literal.

**Accept when:** 200+ table tests pass, one per function and per coercion edge case.
Reference: [expressions.md](expressions.md).

### M3: Schema, template expander and Plan

1. Typed schema over yaml.v3 nodes, with `file:line:col` errors.
2. Loader through a `FileSource` interface (local directory for tests, git mirror in the
   server).
3. Expander: parameter typing, `if/elseif/else/each/insert`, `@alias`, `@self`, `extends`, and
   the limits.
4. Shorthand-to-task normalization ([ADR 0008](adr/0008-shorthands-compile-to-tasks.md)).
5. Plan JSON.

**Accept when:** all `examples/**` compile to golden Plans, and negative cases produce the
expected diagnostics.

### M4: Database, authentication, RBAC

1. Migrations runner and `0001_init.sql`.
2. pgx query layer.
3. argon2id, sessions, API tokens, and `bootstrap-admin`.
4. `rbac.Require`, the seed roles and permissions, and the audit log.
5. Users, roles, projects, API token and audit log API.

**Accept when:** the RBAC matrix test (each route x role → expected 2xx or 403) passes, and
integration tests run against PostgreSQL 16 in Docker (`scripts/testdb.sh`). Reference:
[rbac.md](rbac.md), [ADR 0012](adr/0012-sessions-tokens-and-route-permissions.md).

### M5: Pools, registration, heartbeat, watchdog; agent connectivity

1. `0002_agents.sql`; registration token, pool, agent and environment API.
2. `/register`, `/heartbeat`, `/jobs/next` (demand matching, then the claim with `SKIP LOCKED`,
   woken by `LISTEN/NOTIFY`) and `/complete`.
3. Environment resources join at registration.
4. Leader election and the watchdog loop, with a grace period after gaps (TD-01).
5. Agent `configure`, `run`, `service install` (Windows SCM and systemd), the heartbeat and poll
   goroutines, and capability detection. A placeholder runner fails each claimed job until M8
   (TD-37).
6. The server serves the agent binaries at `/download/`.

**Accept when:** an agent registers, shows online, is killed, and shows offline within 60 s
(45 s heartbeat timeout + up to 15 s until the next watchdog pass). The Windows build installs as
a service. An automated test runs the first part against a real agent process with the default
timers; the Windows service install is a manual check. Reference: [agents.md](agents.md),
[api/agent-protocol.md](api/agent-protocol.md),
[ADR 0013](adr/0013-agent-registration-claims-and-liveness.md).

### M6: Connections, git mirror, proxy, webhooks, compiler to runs

1. `0003_git.sql`; connection kinds, the connection and pipeline API, and `auth` and webhook
   secrets sealed with `CI_MASTER_KEY`.
2. Mirror cache: one bare repository per repository (`git init --bare`, `gc.auto=0`), fetched
   on demand; read with `cat-file`, `rev-parse`, `diff`, `merge-base` and `log`
   ([ADR 0014](adr/0014-git-mirrors-proxy-and-trigger-queue.md)).
3. Smart-HTTP proxy with job-token auth, protocol v2 `fetch` only, for the pinned SHAs only
   ([ADR 0002](adr/0002-git-creds-job-token-proxy.md)).
4. Webhook verifiers for 4 kinds, with a replay cache.
5. Trigger modes (`webhook`, `poll`, `both`) and the poller, with a baseline on the first poll
   ([git-hosts.md](git-hosts.md#3-polling)).
6. `trigger_events` deduplication shared by webhooks and polls, and the trigger queue workers
   that turn events into runs ([git-hosts.md](git-hosts.md#4-deduplication)).
7. Trigger, PR, path and tag matching; the schedules cron runner on the leader; repository and
   pipeline resource triggers, read from each pipeline's default branch.
8. Manual queue with runtime parameters; run names and `$(Rev:r)` counters.

Runs stay `queued`: nothing runs them until M7 and M8.

**Accept when:** a push to a local bare repo creates a run with pinned SHAs. With
`triggerMode: poll` and no inbound path, a push starts a run within one interval plus jitter. A
change seen by both a webhook and a poll starts one run. The first poll of a repository starts no
runs. Reference: [git-hosts.md](git-hosts.md).

### M7: Scheduler and deployment strategies

Done. What shipped:

1. `0004_scheduler.sql` and the leader's reconcile loop (`internal/server/scheduler`): stage and
   job rows from the run's start, the stage and job graph, server-side conditions with
   `dependencies` and `stageDependencies` (direct dependencies only), `$[ ]` values,
   `counter()` (one value per run), variables merged by scope with the run-time predefined values
   on top, and the job message ([ADR 0015](adr/0015-scheduler-reconcile-deployments-and-status-outbox.md)).
2. Matrix, parallel and `maxParallel`; a leg's outputs as `<leg>.<step>.<var>`.
3. `pool: server` jobs (`internal/server/servertasks`): only `Wait@1` runs. `ManualApproval@1`
   moved to M10 and `HttpRequest@1` in `pool: server` to M12; until then a server job that reaches
   one fails with the milestone in the message.
4. Deployment without a resource; the rolling engine and `runOnce`: target snapshot, batch
   sizing, the halt rule, outcome hooks as separate dispatches pinned to the lifecycle agent, and
   output keys per hook and target ([deployment-strategies.md](deployment-strategies.md)).
5. Output variables reported in `complete` (64 KiB at most) and the cancel cascade, with
   `POST /api/runs/{id}/cancel`. `lockBehavior` is carried in the Plan and takes effect with the
   `exclusive_lock` check in M10.
6. Git status reporter: the outbox, the run that owns a status, and retries
   ([git-hosts.md](git-hosts.md#5-status-reporting)), with `gitStatus` on the run and
   `statusState` on the connection.
7. Pinned hooks reconciled with the M5 watchdog: an outcome hook waits for its agent for one job
   timeout after it is queued, then an `on.failure` hook is skipped and an `on.success` hook
   fails. The 5-minute pinned-offline rule applies to lifecycle dispatches only.
8. Pinned work stays inside the token's scope: a claim of a deployment target's dispatch checks
   that the target's resource still belongs to the claiming agent, and the watchdog fails such a
   dispatch with `TargetRemoved` once it no longer does, or with `AgentDisabled` when its agent is
   disabled.
9. `runs.Finished` is called in the transaction that sets a run's final status.
10. The fork policy: a run from a fork waits until a user with `runs.queue` authorizes it
    (`POST /api/runs/{id}/authorize`), and its jobs get no secrets or connections. Its deployment
    jobs, and jobs whose pool holds an environment's agent, failed; M10 replaced this rule with
    the environment checks.
11. The connection used as a step input is checked again when the job starts.
12. Pipeline triggers with a `stages` filter fire when every listed stage succeeded, checked when
    the upstream run finishes ([TD-51](tech-debt.md#register)). Pull request runs fire no
    pipeline trigger.
13. `pr.autoCancel`: a new push to the pull request, a close and a merge cancel its older
    unfinished runs.
14. A predefined variable wins over a user variable of the same name, in any letter case.
15. Manual stages (`POST /api/runs/{id}/stages/{name}/start`) and the run timeline
    (`GET /api/runs/{id}/timeline`).

**Accept when:** simulation tests with fake agents cover the halt rule, percentage batch sizing,
`AgentLost`, and `on.failure` / `on.success` placement. Against a fake git host, a pull request
run posts pending then success on the pull request head under `ci/<statusName>`, a `5xx` is
retried, and a `401` stops and shows on the run. Reference:
[deployment-strategies.md](deployment-strategies.md), [git-hosts.md](git-hosts.md#5-status-reporting).

How it is met: `TestRollingSimulation` (`internal/server/scheduler/sim_test.go`) drives a
10-target rolling deployment at `25%` with fake agents that claim and complete through the agent
statements: batches of 3, 3, 3 and 1, a failure in batch 2 that halts the rollout, a lost agent
whose `on.failure` runs when it returns, and the same dispatches with one leader, a new leader at
every reconcile, and two leaders at once. The deployment tests beside it (`deploy_test.go`) cover
`on.success` placement and an outcome hook whose agent never returns. `TestSchedulerAcceptance`
(`internal/server/cli/scheduler_e2e_test.go`) runs `serve` against a fake host: a pull request
run on a `github` connection posts `pending` then `success` under `ci/<statusName>`, a `503` is
retried after the backoff, and a `401` stops the row and shows on the run's `gitStatus` and the
connection's `statusState`.

### M8: Agent executor

Done. What shipped:

1. `0005_executor.sql` and the executor (`internal/agent/executor`): the step loop, step
   conditions with `Agent.JobStatus`, `$(var)` macros, the step environment with a deny-list of
   names a variable never maps onto, `timeoutInMinutes`, `retryCountOnTaskFailure` (at most 10,
   never after a cancel or timeout) and `continueOnError`
   ([ADR 0016](adr/0016-agent-executor-spool-and-job-reports.md)).
2. `CommandLine@1`, `BashScript@1` (Git for Windows bash on Windows), `PowerShellScript@1` and
   `PythonRun@1`.
3. The `##ci` parser and the masker: case-insensitive commands, unknown and malformed commands
   kept as text with one warning, secrets masked from the setter line on
   ([logging-commands.md](logging-commands.md)).
4. Every masked line spooled to `<work>/_spool`, then sent in batches of one step; step records
   and secret variables through the job routes; at most 1,000,000 lines per dispatch. The server
   stores them in `timeline`, `log_lines` and `run_variables`, serves the logs and the step
   records through the REST API, and deletes logs after `CI_LOG_RETENTION_DAYS`.
5. Checkout through the proxy, with the job token in git's environment only; `clean`,
   `fetchDepth`, sparse checkout, `persistCredentials`, `workspaceRepo` and `s/<alias>`.
6. Process trees: a process group on Linux (SIGTERM, SIGKILL after 5 s), a Job Object on
   Windows. Cancel runs the steps whose condition holds under `canceled()` within the cancel
   grace less 30 s.
7. The M5 code-review follow-ups:
   - the first stop signal lets the current step run for up to 4 minutes, runs no further step,
     and reports through a context the stop does not cancel, so the job ends `Failed` rather than
     `AgentLost`; a second stop signal or a Windows Shutdown kills it;
   - a heartbeat `cancel` for the running dispatch cancels it, and a `401` on any job report
     kills it without `complete`;
   - a claim requeued 3 times fails with `AgentLost` on its next loss;
   - steps run as the agent's service account, which pipeline code can act as; pools and hosts
     are the trust boundary ([security.md](security.md#pipeline-code-on-the-agent)).

**Accept when:** end-to-end runs the hello-world pipeline on Linux and Windows agents.

How it is met: `TestExecutorAcceptance` (`internal/server/cli/executor_e2e_test.go`) wires an
agent loop as `agenthall-client run` does and runs the hello-world pipeline against `serve` and a git host
through the server's git proxy: the run succeeds, the timeline lists its four steps, and their
logs read back through the API. A second pipeline masks a secret and prints 10,000 lines, all
stored, within 2 s of the bare script. The Windows half is a manual run of the cross-compiled
`agenthall-client.exe` on a Windows host against the server in Docker.

### M9: Artifacts and redeploy guard

Done. What shipped:

1. `0006_artifacts.sql` and the object store (`internal/server/objects`, the S3 SDK): presign,
   commit and resolve routes for agents, insert-only `artifacts` rows (a trigger lets only
   `admin_prune` set `pruned_at`), and object keys that carry the dispatch id
   ([ADR 0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md)). Settings:
   `CI_S3_ENDPOINT`, `CI_S3_PUBLIC_ENDPOINT`, `CI_S3_BUCKET`, `CI_S3_REGION`,
   `CI_ARTIFACT_RETENTION_DAYS` and `CI_ARTIFACT_KEEP_RUNS` ([configuration.md](configuration.md)).
2. `ArtifactPublish@1`, `ArtifactDownload@1` and the deploy-hook auto-download on the agent:
   archives spooled to a temporary file, sha256 checked before extraction, every entry checked
   before any file is written, and the artifact folder emptied first.
3. `POST /api/runs/{id}/redeploy` with the plan rewrite
   ([ADR 0005](adr/0005-redeploy-guard-plan-rewrite.md)): only a `Succeeded` build run that is
   not a pull request run or a redeploy; `current` resolves to the source run on the server; a
   redeploy reports no git status and starts no pipeline triggers.
4. Reads are limited to the run's own project; downloads from another project fail closed until
   a grant exists ([TD-57](tech-debt.md#register)). Fork pull request runs are sealed off.
5. A pipeline resource's `version` is the source run's build number ([TD-43](tech-debt.md#register)
   resolved).
6. Retention: once a day, and at each leader term start, the leader prunes old artifacts outside
   the keep set and deletes the objects of pruned artifacts and of uploads never committed
   ([TD-20](tech-debt.md#register) resolved).
7. Open item O3 settled: a redeploy checks out template repositories at the source run's pinned
   commit, fetched onto the mirror before the run is created ([TD-04](tech-debt.md#register)
   resolved).

**Accept when:** guard unit tests pass, and end-to-end a redeploy of run N-2 deploys the N-2
sha256. Reference: [artifacts-and-redeploy.md](artifacts-and-redeploy.md).

How it is met: `TestRewriteForRedeploy` (`internal/server/runs/redeploy_test.go`) checks the
guard: only deployment jobs, no `checkout: self`, no empty stage, and `dependsOn` cut to what
remains. `TestRedeployAcceptance` (`internal/server/cli/artifacts_e2e_test.go`) runs `serve` and
an agent: three runs on three commits publish different bytes, and a redeploy of the oldest runs
no build stage, deploys exactly its bytes, checked against the stored sha256, and checks out its
pinned template commit after the template branch moved. It uses the SeaweedFS test container of
`scripts/testdb.sh` when `CI_TEST_S3_ENDPOINT` is set, else an in-memory fake store.

### M10: Environment checks and approvals

Done. What shipped:

1. `0007_checks.sql` and the checks routes: `GET` and `POST /api/environments/{id}/checks`
   replace an environment's whole list, validated by `internal/server/checks` (one check per
   kind, approval defaults, approvers by username) and audited as `environment.checks.update`
   ([ADR 0018](adr/0018-environment-checks-approvals-and-locks.md)).
2. The stage gate in the scheduler's reconcile: `branch_control`, `required_template`, `approval`
   and `exclusive_lock`, for every environment a stage deploys to, in stored order. A failed check
   fails the stage and the run, with the reason on the stage's jobs. A waiting stage keeps the
   status `waiting` with the reason `approval` or `lock`; a run whose only work waits for a person
   has `waitingReason: approval`. `lockBehavior` takes effect with the lock: `runLatest` cancels
   older waiting runs of the same pipeline only.
3. The approvals API: `GET /api/approvals` and `POST /api/approvals/{id}/approve` and `…/reject`,
   with `kind`, `project` and the `canceled` status. The routes are gated at `approvals.view`; the
   handler applies `approvals.decide` (the permission names of M14b), the approver lists, the self-approval rule and one decision per
   user. Approvals expire in the leader's reconcile, audited as `approval.expire`. A trigger-started
   run has no requester ([TD-59](tech-debt.md#register)).
4. `ManualApproval@1` in `pool: server` jobs, on the same approval records and routes, with
   `onTimeout` and the self-approval input ([tasks/ManualApproval.md](tasks/ManualApproval.md)).
5. Runs from forks deploy through the environment checks. The claim offers a fork run's dispatch
   only to an agent that is a resource of no environment other than those its stage deploys to,
   so an agent that joins an environment after the job started cannot take it
   ([TD-53](tech-debt.md#register) resolved; [TD-62](tech-debt.md#register) added).
6. The git status descriptions `Waiting for approval: <environment>`,
   `Waiting for lock: <environment>` and `Approval expired`
   ([git-hosts.md](git-hosts.md#51-what-is-reported)), and the job instance `issues` in the
   timeline.
7. Approval and lock waits move on the scheduler's 2 s tick ([TD-60](tech-debt.md#register)); a
   stage that needs several locks queues on one at a time ([TD-61](tech-debt.md#register)).
8. Deferred: the `checks` count on `GET /api/environments` and the approval screens move to the
   web UI (M14). Since M14b approvals are decided on the run page.

**Accept when:** end-to-end shows that a Developer's approve gets 403, self-approval is refused,
a Release Manager's approve releases the stage, and a feature branch is blocked by branch
control. Reference: [environments-and-approvals.md](environments-and-approvals.md).

How it is met: `TestApprovalAcceptance` (`internal/server/cli/approvals_e2e_test.go`) runs
`serve` and an agent, with `production` given a `branch_control` check on `refs/heads/main` and
an approval for `release_manager` through the API. Release Manager `rm.lee` queues a run of
`main` by hand; the stage waits for approval and the run's `waitingReason` is `approval`.
Developer `dev.tan`'s approve gets `403`, `rm.lee`'s own approve gets `409` with the
self-approval message, and Release Manager `rm.ong`'s approve releases the stage: the deployment
runs on the agent and the run succeeds. A run of `feature/x` fails at branch control, with the
issue on its deployment job, no dispatch and no approval. Store, API and scheduler tests cover the
other rules against the `pipelines-testdb` container, a leader change while a stage waits
included.

### M11: Secrets, library, secure files

Done. What shipped:

1. The envelope is the existing `CI_MASTER_KEY` sealer (AES-256-GCM, a version byte and a purpose
   as additional data), with the purposes `variableGroup.secrets` and `secureFile.content`
   ([ADR 0019](adr/0019-secrets-variable-groups-and-secure-files.md)). Key rotation stays
   [TD-07](tech-debt.md#register).
2. `0008_library.sql` and the library routes `/api/variable-groups` and `/api/secure-files`, at
   `*.read` and `secrets.manage` (the `variablegroups.*` and `securefiles.*` permissions since
   M14b) in the row's project, audited without values
   ([api/rest.md](api/rest.md#apivariable-groups)). A group keeps its plain values readable and
   its secrets in one sealed blob; a secure file is sealed in PostgreSQL, at most 1 MiB
   ([TD-65](tech-debt.md#register)). Any pipeline of the project may use them
   ([TD-64](tech-debt.md#register)).
3. `- group: <name>` in a list-form `variables` block: run creation refuses a missing group, the
   scheduler merges plain values and keeps only the names of secrets
   (`dispatches.secret_refs`), and the claim opens them into the job message it answers with.
   A job gets the secrets of the groups in its scope and the secret outputs it maps; a run from a
   fork gets none ([variables.md](variables.md#variable-groups)).
4. Server-side masking of every text an agent sends before it is stored, with the masker moved to
   `internal/mask` and shared with the agent ([security.md](security.md#5-masking-pass-2-server);
   the server side of [TD-03](tech-debt.md#register) resolved).
5. `SecureFileDownload@1` on the agent, through `POST /dispatches/{id}/secure-file`
   ([tasks/SecureFileDownload.md](tasks/SecureFileDownload.md); runtime `secureFile`,
   `retryCount` and `socketTimeout` are [TD-67](tech-debt.md#register)). Pipeline-settings
   variables cannot be secret ([TD-66](tech-debt.md#register)).
6. Deferred: resolved connections in the job message and `CI_SECRET_<NAME>` for plugin tasks
   (M12), and the Library page of the web UI (M14).

**Accept when:** end-to-end, a search for the secret value in `log_lines`, the Plan and the
timeline returns 0 rows. Reference: [security.md](security.md).

How it is met: `TestSecretsAcceptance` (`internal/server/cli/secrets_e2e_test.go`) runs `serve`
and an agent whose claimed messages are rewritten so the executor treats the group's secret as a
plain variable and masks none of it, as an agent older than M11 would. An Admin creates group
`docker-api-secrets` and uploads `release.keystore` through the API. Job `A` maps the secret
through `env`, prints it plainly and in base64, sets it as a secret output and downloads the
secure file; job `B` maps that output and prints it. The run succeeds, the stored lines show
`***`, and a search for the value and its base64 form in `log_lines`, `runs.plan`, the
dispatches' messages, issues, outputs and secret refs, the timeline, job issues, artifact
properties, the audit log and the groups' `variables` returns 0 rows. Store, API, scheduler,
dispatcher and executor tests cover the other rules against the `pipelines-testdb` container.

### M12: Tier 1 task catalogue

Done. What shipped:

1. All 20 Tier 1 tasks run natively. The agent gains runners for `FileCopy@1`, `FileDelete@1`,
   `FileArchive@1`, `FileExtract@1` (an ordered glob matcher and standard-library zip, tar and
   gzip), `ConfigTransform@1` (a Go XDT engine with an XPath subset,
   [TD-71](tech-debt.md#register)), `PipelineCache@1`, `ContainerImage@1` and
   `ComposeServices@1` (the `docker` and `docker compose` CLIs with a per-job docker config),
   `HttpRequest@1`, and `IISSiteDeploy@1` and `IISSiteManage@1` (`appcmd`, Windows agents only)
   ([ADR 0020](adr/0020-tier1-tasks-connections-cache-and-server-http.md)). Inputs a v1 runner
   cannot honour are compile errors: `waitForCompletion: 'true'`
   ([TD-69](tech-debt.md#register)), the Web Deploy inputs ([TD-70](tech-debt.md#register)),
   the cloud connection inputs and `pathToSevenZipTool`.
2. The task registry keeps the built-in manifests (no plugin import in v1). The compiler
   enforces each manifest's conditional inputs on literal values, an empty value counting as
   unset ([TD-35](tech-debt.md#resolved) resolved), and the server adds each task's manifest
   demands to every dispatch that an agent pool routes: `bash`, `docker`, and
   `Agent.OS -equals Windows` for the IIS tasks ([TD-56](tech-debt.md#resolved) resolved;
   demands that depend on input values stay [TD-74](tech-debt.md#register)).
3. `HttpRequest@1` runs in `pool: server` jobs as well as on agents. A server request goes only
   to an admin-registered generic connection, leaves from a 16-slot worker pool on the leader
   outside any scheduler transaction, and is delivered at least once; its outputs do not reach
   later jobs and a secret variable in its inputs fails the step
   ([TD-72](tech-debt.md#register)).
4. `0009_tasks.sql` adds `cache_entries`, `run_server_results` and `dispatches.connection_refs`.
   Jobs that name a registry or generic connection receive its URL and auth in the claim answer
   only, masked on both sides; a run from a fork receives none, and a connection gone by claim
   time fails the dispatch with `ConnectionMissing`
   ([api/agent-protocol.md](api/agent-protocol.md#connections); a name known only at run time
   is [TD-75](tech-debt.md#register)).
5. The cache routes `/cache/restore`, `/cache/save` and `/cache/commit` keep entries per pipeline
   and branch scope for 7 days after their save
   ([api/agent-protocol.md](api/agent-protocol.md#cache-restore-save-and-commit); no purge route,
   [TD-73](tech-debt.md#register)).
6. `CI_ALLOW_UNSAFE_XDT` is dropped: `xdt:Import` is always refused.

**Accept when:** each task has unit tests (Windows-only IIS tasks run under a `windows`-tagged
test against a temporary site, or are skipped with a reason). Reference:
[tasks/README.md](tasks/README.md).

How it is met: every runner has unit tests in `internal/agent/executor` (`files_test.go`,
`glob_test.go`, `archivetask_test.go`, `configxform_test.go`, `xdt_test.go`, `cache_test.go`,
`docker_test.go`, `httprequest_test.go`, `iis_test.go`), and `internal/httptask`,
`internal/server/scheduler`, `internal/server/api`, `internal/server/dispatcher` and
`internal/server/store` cover the server side against the `pipelines-testdb` container. The
`docker`, `docker compose` and `appcmd` command lines come from pure builders that the tests
check on every platform. `TestIISWindows` (`iis_windows_test.go`, `windows` tag) creates a site
and an app pool over a temporary folder, deploys into it with a backup, stops and starts it, and
restores the backup; it skips with a reason when `appcmd.exe` is missing or the process is not
elevated. A Windows end-to-end runner stays [TD-13](tech-debt.md#register).

### M13: (moved to post-v1)

Container jobs were deferred on 2026-10-21 and built after v1, on 2026-10-29. See [Post-v1](#post-v1-deferred-2026-10-21).

### M14: Web UI (React SPA)

Done. What shipped:

1. The design plan came before any markup: [web-ui.md](web-ui.md#19-visual-design) section 19,
   "Visual design", with six named colours, system font stacks only (common UI fonts are OFL,
   outside the allowed licences), wireframes, principles, and a review against the brief. Light
   theme only.
2. The SPA in `web/`: plain JavaScript and JSX, React and React DOM 19.3.0 as the only runtime
   dependencies, built by one esbuild call into hashed files
   ([ADR 0021](adr/0021-web-ui-spa-embed-and-live-logs.md)). Router, fetch wrapper and poll hook
   are house code; pure logic in `web/src/lib/` has `node:test` self-checks that run before
   every build. `scripts/web.sh` runs `lock`, `build` and `e2e` in pinned Docker images
   (`node:24.21.0-trixie-slim`, and the Playwright image of the `@playwright/test` pin), so Node
   is never needed on the host. `make web` calls it, and `deploy/server/Dockerfile` builds the
   bundle in a Node stage, so a released image always carries the UI.
3. `agenthall-server` embeds `web/dist` with `go:embed` and serves it outside `/api/`: deep links answer
   `index.html`, hashed assets are cached for a year, and a plain Go build serves a placeholder
   that names `make web`. The page carries a strict Content-Security-Policy, and server text
   renders as text only ([security.md](security.md#threat-model)). With its own TLS the server
   now offers HTTP/2.
4. Every screen of [web-ui.md](web-ui.md): Login and Choose a password, My account, the
   Dashboard (failing pipelines, pending approvals, what's deployed where, agents, recent runs),
   Pipelines with the queue dialog, the run page (track, jobs, dispatch grid, live log), the
   approvals screen (replaced in M14b by approvals on the run page), Environments with the checks editor, Pools and agents, Registration tokens,
   Connections, Library, Tasks, Users and roles, and the Audit log.
5. API additions ([api/rest.md](api/rest.md)): `project` on run objects, `GET /api/runs`, the
   pipeline `lastRun` and `failing=true` filter, the parameters route, `canApprove` and
   `cannotApproveReason` from one eligibility function shared with the approve call,
   `GET /api/projects/{p}/deployments/current`, `GET /api/tasks`, and the live log stream over
   SSE with resume, a keepalive, a 5-minute lifetime and a per-replica cap. Migration
   `0010_web.sql` records each deployment job's environment
   ([configuration.md](configuration.md#upgrading-to-m14-migration-0010) has the upgrade note).
6. `internal/lint/npm_license_test.go` checks the lockfile's licences and `NOTICE`
   ([TD-33](tech-debt.md#resolved) resolved), and the SPDX lint covers the web sources.
7. Deferred with tech-debt rows: runs list filters and the stage strip, `sourceMessage`,
   `waitedSeconds`, pipeline edit, artifact download, approval filters, the environment
   Deployments tab, the other deployed-where lines, a single-pipeline `GET` and the `gitStatus`
   refresh after a final run (TD-76 to TD-85); the design's shortcuts are TD-86 to TD-91.

**Accept when:** the browser test flows pass (see [UI checks](#ui-checks)).

How it is met: `scripts/web.sh e2e` builds the bundle, starts `TestWebHarness`
(`internal/server/cli/web_e2e_test.go`, only with `CI_WEB_E2E=1`) in process with in-process
agents on the real agent protocol, a gittest repository and seeded projects, users and pipelines,
on the `pipelines-testdb` and `pipelines-tests3` containers, and runs the Playwright flows in
`web/e2e/flows/` with Chromium in the harness's network namespace. The flows cover each UI check
below and a smoke flow that opens every navigation screen as an admin; every flow fails on a
console error, a page error or a Retry panel. Go tests cover each new route against the
`pipelines-testdb` container, permission denials included, and run every `cannotApproveReason`
through both the list and the approve call. A load test holds 1,000 streams from one session
and shows a heartbeat and a log write are not delayed.

### M14b: Roles, robots, audit chain and the redesigned UI

Done. What shipped ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)):

1. Roles are sets of grants over a fixed permission catalogue (`internal/server/rbac/catalogue.go`,
   `GET /api/permissions`), each grant scoped All or Own. Built-ins are Admin, User, Viewer and
   Own; `release_manager` and `developer` stay as editable roles. Migration `0011_access.sql` maps
   every old permission, so `approvals.decide` replaces the old approve permission
   ([rbac.md](rbac.md)).
2. Guards: a user grants or assigns only what they hold, only a global Admin changes their own
   assignments, and the last enabled global Admin cannot be disabled or demoted.
3. Registration splits into tokens (1 to 365 days) and robots, which never expire and can be
   rotated or revoked ([agents.md](agents.md)).
4. Audit rows are sealed into a SHA-256 hash chain by a sealer on the leader; `agenthall-server audit
   verify`, the verify API and the Audit screen check it.
5. The Guide renders the task pages and the authoring references, each task marked Available or
   Not in v1.
6. Approvals are decided in a banner and review panel on the run page; the approvals inbox is
   gone and the Dashboard lists the approvals waiting for the user. Pipelines gain folders and
   per-pipeline tabs, and each environment has a page with its deployments and checks. The SPA is
   redesigned as an app shell with light and dark themes.
7. TD-77 and TD-82 resolved; TD-92 to TD-98 added.

**Accept when:** the browser test flows pass (see [UI checks](#ui-checks)).

How it is met: `scripts/web.sh e2e` runs the Playwright flows in `web/e2e/flows/` against
`TestWebHarness`, with screenshots at 1280 and 360 px in both themes. Go tests cover the
catalogue, the route matrix, Own scope, the guards, robots and the audit chain.

### M14c: Web UI on Vite and Tailwind CSS

Done. What shipped ([ADR 0024](adr/0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md)):

1. The SPA builds with Vite and is styled with Tailwind CSS v4; `web/dist.test.mjs` checks every
   build for inline script or style, more than one script or stylesheet, and `data:` URIs. The
   CSP and the embed are unchanged.
2. Every screen is redrawn after the owner's reference prototype ([web-ui.md section
   19](web-ui.md#19-visual-design)): ruled rows, heavy wide headings, the stage rail on the run
   page, Archivo and JetBrains Mono bundled under OFL-1.1, icons from lucide-react. Screens,
   routes, copy and API calls are unchanged.
3. The licence lint allows OFL-1.1 for `@fontsource-variable/` packages and names its build-only
   exceptions (`lightningcss*` under MPL-2.0, `tslib` under 0BSD).
4. The flows read the audit chain, the task status and the log viewer by attributes, not classes.
5. TD-110 and TD-111 added.

**Accept when:** the browser test flows pass with screenshots of every screen.

How it is met: `scripts/web.sh e2e` runs every flow, including a check that the bundled face
keeps tabular figures, and `docker build -t agenthall-server:local deploy/server` builds the bundle in the
server image.

### M14d: Web UI feedback changes

Done. What shipped ([ADR 0025](adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md)):

1. Project, pool, environment and folder names keep the case typed and are unique and found
   without it. Migration `0012` adds the case-folded unique indexes, and the server resolves any
   case to the stored spelling once, at the edge ([api/rest.md](api/rest.md#conventions)). A role
   id is folded to lower case; a role name that matches another in any case is refused.
2. `POST /api/regtokens/{id}/renew` sets an expired or active token's expiry to now plus 1 to 365
   days under the same value, with the permission `regtokens.renew` and an audit row
   ([agents.md](agents.md)).
3. Pipeline folders are records: `GET`, `POST` and `DELETE /api/projects/{p}/folders`, with the
   permissions `pipelines.folders.create` and `pipelines.folders.delete`. An empty folder survives
   a reload and one spelling is kept per folder.
4. The web UI has one overlay layer ([web-ui.md section
   19](web-ui.md#overlay-layer-dialog-rail-and-tabs)): menus and lists are top-layer popovers
   that close on an outside click, focus leaving, Escape and navigation, and every form is a
   centred dialog. The side sheet is gone.
5. The sidebar lists projects as links in a first Projects category, its categories collapse, and
   the whole sidebar folds to an icon rail; the project select is gone. Pools and agents are two
   tabs under one sidebar item. The Tasks screen is removed and `/tasks` opens the Guide; its API
   and permissions stay. Tokens has Renew and Pipelines has New folder. (M14e later took the Projects
   category out of the sidebar for a project switcher above the page title.)
6. `agenthall-server seed-demo --i-understand-this-is-demo-data` fills an empty database with sample data
   for every screen and refuses to run against real work ([configuration.md](configuration.md)).
7. TD-112 to TD-116 and TD-122 added.

**Accept when:** the browser test flows pass with screenshots of every screen, including the
case, sidebar, dialog, overlay and token renewal flows.

How it is met: `scripts/web.sh e2e` runs every flow, among them `case.spec.js` (a project opened in
another case lands on the stored spelling, and a project, pool or environment that differs only
by case is refused), `sidebar.spec.js`, `dialogs.spec.js`, `overlay.spec.js` and `tokens.spec.js`.
Go tests cover migration `0012`, the names edge, renew, folders and `seed-demo`.

### M14e: Pipelines flow, reruns, retention leases, detailed job logs and the New pipeline page

Done. What shipped ([ADR 0026](adr/0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md)):

1. A rerun is a new attempt of a stage inside the same run: `POST /api/runs/{id}/stages/{name}/rerun`
   with the permission `runs.rerun`, in the modes `stage`, `failed` and `all`. The run reopens, a
   rerun stage asks its environment's checks again, and artifacts, approvals and deployments keep
   their history per attempt ([environments-and-approvals.md](environments-and-approvals.md#reruns),
   [artifacts-and-redeploy.md](artifacts-and-redeploy.md#attempts)). Migration `0013` holds the
   schema and grants `runs.rerun` and `runs.retain` to every role that holds `runs.queue`.
2. Retention leases name why a run keeps its artifacts: a pin a person makes (`runs.retain`) and
   four derived kinds that the pruner and the leases route compute with one query
   ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-leases)).
3. The job log has an `Initialize job` and a `Finalize job` step, a kind and masked inputs on
   every step record, task statistics, folding groups, search, a raw download and line links
   ([logging-commands.md](logging-commands.md#standard-step-output),
   [api/agent-protocol.md](api/agent-protocol.md#standard-records)). The protocol stays `v1`.
4. The Pipelines screens (Recent, All, Runs with filters, the pipeline page, favourites) and the run
   page (retention banner, summary card, stage cards with rerun, repositories, environments, the
   jobs view) follow the reference flow ([web-ui.md](web-ui.md#5-pipelines),
   [web-ui.md](web-ui.md#6-run)). The Runs list takes `q`, `state`, `repository`, `requestedFor`
   and `branch`, which resolves TD-76.
5. The New pipeline wizard is a page that lists repositories per connection kind, offers starters
   and checks the real file; the user commits the YAML ([web-ui.md](web-ui.md#21-the-new-pipeline-wizard),
   [git-hosts.md](git-hosts.md#11-listing-repositories)).
6. The sidebar's Projects category is a project switcher above the page title, and the collapsed
   rail has no scrollbar and CSS tooltips. `seed-demo` gains reruns, pins, favourites and detailed
   logs ([configuration.md](configuration.md)).
7. TD-117 to TD-121, TD-123 and TD-126 to TD-138 added; TD-76 resolved.

**Accept when:** the Go tests for attempts, leases, the runs filters, the log routes and the wizard
pass, and the browser flows `rerun.spec.js`, `retention.spec.js`, `runpage.spec.js` and
`wizard.spec.js` pass with screenshots at 1280px and 360px.

### M15: Examples, docs, end-to-end harness

Done. What shipped ([ADR 0023](adr/0023-e2e-harness-docs-drift-tests-and-shared-listener.md)):

1. Every example file compiles against the real engine: `TestExamples`
   (`internal/server/compiler/examples_test.go`) compares each Plan with a stored golden Plan.
2. `test/e2e/run.sh` runs the [end-to-end scenario](#end-to-end-scenario) on real containers.
3. The `docs/*` set brought in line with the code. Each page's status line says what v1
   implements. Two tests keep the documented routes (`internal/server/api/docs_test.go`) and
   environment variables (`internal/server/config/docs_test.go`) equal to the code.
4. Residual risks fixed: a `pool: server` `HttpRequest@1` attempt waits at most 300 s, a cache
   key over unreadable files is a miss, cache transfers have a size-based deadline, the log
   viewer stops on a lost log, a secure-file ref matches by name first (new all-digit names get
   `422`), the `ci_run` and `ci_dispatch` listeners share one loop, and three agent tests skip or
   pass on Windows.
5. Residual risks recorded: TD-99 to TD-102 ([tech-debt.md](tech-debt.md#register)). TD-12 is
   resolved.

**Accept when:** the full [end-to-end scenario](#end-to-end-scenario) passes.

How it is met: `test/e2e/run.sh` builds the server image, starts PostgreSQL 16, the object store,
a local git host, the server and three agents in containers, and drives the scenario through the
API from a Go driver (`test/e2e/e2e_test.go`). It exits 0 on a pass and otherwise names the
failed step. `make test` does not run it.

## Post-v1 (deferred 2026-10-21)

Deferred because the v1 need (build, then rolling deploys to the IIS and Docker fleets with
approvals and redeploy) does not require them. The docs keep their design so the v1 code leaves
room for them. Until an item is built, the compiler rejects its keys with a "not supported yet" error.

| Item | Design doc | Why it can wait |
|---|---|---|
| Container jobs: `container`, `services`, `resources.containers`, step `target` (old M13) | [yaml-reference.md](yaml-reference.md#container-jobs), [agents.md](agents.md#container-jobs) | Built 2026-10-29 ([ADR 0030](adr/0030-container-jobs-same-path-mounts.md)): Linux agents with Docker, the job network, registry logins in the job's docker config, health-checked services, the job and target containers with same-path mounts, `docker exec` with values passed by name, and cleanup at the job's end and the agent's start. Deployments to VM resources run no containers ([TD-223](tech-debt.md#register)); Windows container jobs stay open (O6) |
| Plugin SDK: `task.yaml` import, node/pwsh/process handlers, `sdk/node`, `sdk/powershell`, node externals | [plugin-sdk.md](plugin-sdk.md) | Built 2026-10-29 ([ADR 0029](adr/0029-plugin-tasks-import-and-agent-runtime.md)): import by CLI and API, compile-time pinning, the agent's bundle cache, handlers and SDKs (`deploy/client/sdk/`), and the Guide's Import button. Node comes from the tool cache instead of externals (TD-101 stays open) |
| `agenthall-migrate` tool (old M15 step 1) | [migration/README.md](migration/README.md) | Built 2026-10-29: `tools/migrate/`, a separate Go module, with its task map and input renames generated from `migration/` and golden tests |
| Tier 2 and Tier 3 tasks | [tasks/README.md](tasks/README.md), [ADR 0028](adr/0028-tier2-tasks-ship-by-manifest.md) | In progress since 2026-10-28, batch by batch: every T2 task is built (T2-1 to T2-6, 2026-10-28): the tool cache, the `package-feed` connection kind and the test-results store with the run page's Tests tab came with them. Tier 3 batches T3-1 to T3-5 are built (36 of 39 tasks, with the `kubernetes` connection kind and git connections in task inputs), and batch macOS builds the other three, `XcodeBuild`, `InstallSigningCertificate` and `InstallProvisioningProfile`, with macOS agent support; neither those tasks nor the macOS agent have run on a real Mac yet ([TD-212](tech-debt.md#register)). The six Gated remote-login tasks are built, with the `ssh` connection kind and `CI_ALLOW_REMOTE_LOGIN_TASKS`; the Cloud and Svc tiers are not planned for now |
| Cloud, Svc and Dep tier tasks (71 of the 160) | [tasks/README.md](tasks/README.md), [migration/task-map.md](migration/task-map.md) | Cloud needs provider adapters and Svc needs platform services, and neither is planned for now; Dep is not planned |

## Verification

### Unit tests (`go test ./...`)

- Expressions: every function and coercion rule.
- Templates: `@alias`, `extends`, typed parameters, `each` / `if` / `insert`, limits.
- Golden examples.
- Rolling batches and the halt rule; matrix `maxParallel`.
- Redeploy rewrite.
- Masker: line splits, multiple secrets, runtime secrets, base64 forms.
- RBAC matrix; webhook verifiers; `##ci` parsing and escapes.
- Task input mapping; the brand-word lint.

### Static checks

- `go vet`, `staticcheck`
- `GOOS=windows go build ./cmd/agenthall-client`
- the licence lints (`internal/lint/license_test.go`, `npm_license_test.go`), in `make test`

### End-to-end scenario

`test/e2e/run.sh` on this host's Docker: PostgreSQL 16, S3-compatible storage, the server image,
a local git host, and 3 Linux agents, each in its own container. The scenario starts with a
successful baseline run, which step 7 redeploys.

1. Agents register with `agenthall-client configure` into pool `linux-docker-builds` and environment `production` (tags
   `docker,orders`).
2. Local bare repos for the app and the templates, with a `generic-git` connection.
3. A push fires the webhook. The build runs on a build agent and publishes `image-ref`.
4. The production stage reaches **Pending Approval**:
   - the Developer's approve gets 403
   - the requester's self-approve gets 409
   - the Release Manager's approve releases it
5. Rolling with `maxParallel: 1`: agent 2's deploy script fails. Expected: agent 3 skipped,
   `on.failure` ran on agent 2, run failed.
6. Re-run with fixed code, then kill agent 1 mid-step. Expected: `AgentLost` within 60 s and the
   rolling halt.
7. Redeploy the older successful run. Expected: no Build stage, no `checkout: self`, the historic
   sha256 verified, approval required again.
8. The secret value is absent from the log rows, the Plan and the timeline.
9. Feature-branch run: blocked by branch control.

### Windows check

Not run in v1: it needs an elevated Windows host. It stays with
[TD-13](tech-debt.md#register)'s Windows end-to-end runner.

`agenthall-client configure --pool windows-iis-prod --environment staging --tags iis`, then
`agenthall-client service install`. Run the IIS deploy stage
([examples/templates-repo/stages/deploy-iis.yml](../examples/templates-repo/stages/deploy-iis.yml))
against a local IIS test site, or against a dry-run script variant that needs no
WebAdministration module when IIS is not installed.

### UI checks

Browser tests cover login, approvals on the run page, live logs, redeploy, and the agent list showing
an agent going offline. On the Dashboard they cover a failed run listed under failing pipelines,
a pending approval approved from its panel, and the deployed-where grid after a successful deploy
and after a halted rolling deploy (shown as mixed).

## Open items

| # | Item | Default if not decided |
|---|---|---|
| O1 | Product name (module, SDK package, binaries) | Settled: AgentHall; `agenthall-client*` binaries; module path remains `github.com/batikair/pipelines` ([ADR 0032](adr/0032-product-name-agenthall.md)) |
| O2 | Identifier for the `ms-git-repos` connection kind | `ms-git-repos` (allowlisted) |
| O3 | Redeploy: allow template-repo checkout at the pinned SHA, or zero git | Settled in M9: pinned-SHA checkout ([ADR 0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md)) |
| O4 | Registry mirror hostname in examples | `registry.internal/mirror/*` placeholder |
| O5 | Commit author email | Settled |
| O6 | Windows container jobs | Post-v1, after the Linux container jobs |
