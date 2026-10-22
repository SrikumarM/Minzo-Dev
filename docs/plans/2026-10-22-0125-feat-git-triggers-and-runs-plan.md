---
title: Connections, Git Triggers and Runs - Plan
type: feat
date: 2026-10-22
topic: git-triggers-and-runs
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Connections, Git Triggers and Runs - Plan

## Goal Capsule

- **Objective:** A push, a pull request, a schedule, a finished upstream run or a manual click turns into a run of the right pipeline, compiled at the exact commit and with every repository pinned to a SHA. This works whether the git host can call the server or not. Agents can later fetch those pinned commits without holding any git credential.
- **Means:** Roadmap milestone M6 (`docs/roadmap.md`, M6). It adds connections, pipelines, the per-replica git mirror, the job-token git proxy (ADR 0002), webhooks and polling through one deduplicated queue (ADR 0010, `docs/git-hosts.md`), trigger and schedule matching, and the manual queue. The trigger, schedule, run-name and webhook TBDs these need are settled here.
- **Product authority:** This plan covers roadmap milestone M6 only. Dispatching and finishing runs (M7), status reporting (M7), checkout and steps on the agent (M8), artifacts and redeploy (M9), secrets and variable groups, and the web UI (M14) are later milestones and not active scope.
- **Execution profile:** Build and test only inside the `golang:1.27` image through `scripts/dev.sh`, with the `pipelines-testdb` PostgreSQL container. No commit until M15 or until the user asks.
- **Stop conditions:** Stop and report if git protocol v2 fetch-by-SHA cannot be restricted to pinned commits through `git http-backend`, or if a decision below proves unworkable against the M1 to M5 code.
- **Open blockers:** None.

---

## Product Contract

### Summary

Admins add git connections with encrypted credentials and register pipelines against a repository. Changes reach the server by webhook, by polling, or both, through one deduplicated queue. That queue compiles the pipeline at the changed commit, applies the trigger filters, and creates runs with pinned SHAs. Schedules, manual queueing and resource triggers create runs the same way. A read-only git proxy serves those pinned commits to agents that hold a job token.

### Problem Frame

After M5 the server can register agents and hand a claimed job to one. It still has no way to know that code changed, so nothing creates work. No service connection holds git credentials, and no mirror exists to read `pipeline.yml` from. The compiler from M3 takes a file source and a resolver as interfaces, and nothing supplies them yet. No run record exists that the scheduler could pick up.

Every later milestone depends on this. The scheduler (M7) needs runs to dispatch. Checkout (M8) needs pinned SHAs and a proxy that does not leak credentials to agents. Redeploy (M9) needs the pinned SHAs of an earlier run. Many teams run the server on an internal network that a cloud-hosted git host cannot reach. For them, webhooks alone would mean runs never start.

The design fixes most of the behaviour (`docs/git-hosts.md`, ADR 0002, ADR 0010, `docs/api/rest.md`). Some items are left open and settled here:

- the auth shape per connection kind, and the webhook headers of two kinds;
- what a replica does when it lacks a pinned commit (TD-08);
- which revision of the pipeline file defines schedules and the poll set;
- the filter and cron semantics;
- the run name format;
- whether a pull request run builds the head or a merge result.

### Key Decisions

- **M6 creates runs; M7 dispatches and finishes them.** A run is created queued, with its compiled plan and pinned SHAs, and stays queued until the scheduler exists. The one exception is a run whose pipeline could not be compiled, which is created finished (R28). Run completion is M7's. M6 supplies the start logic for completion-driven triggers, and M7 calls it. Governs R24, R25, R30.
- **A connection belongs to one project and reaches its host over HTTPS.** Its URL is the host's base address. A pipeline or repository resource names the repository path under it. This replaces the per-repository URL in the `docs/api/rest.md` example, so one connection serves every repository its token can read. Governs R1, R2, R6.
- **Each replica fetches what it lacks.** A replica missing a pinned commit fetches it from the host before it serves or reads it. Routing each dispatch to the replica that pinned it would need a sticky load balancer that the deployment does not have. This closes TD-08. Governs R10, R14.
- **Rules that live outside the pushed commit come from the default branch.** The poll set, schedules, repository-resource triggers and pipeline-resource triggers are read from the pipeline file on the pipeline's default branch. Push and pull request filters are read from the file at the changed commit. A branch or pull request therefore cannot add work or spend a connection's API budget. Governs R8, R22, R25, R26.
- **Filters follow one predictable rule set.** `*` matches across `/`. Short and full ref names are both accepted. Exclude wins over include. Tags start runs only when included. A missing `pr` key means every target branch, like a missing `trigger` key. Governs R23.
- **Pull request runs build the head commit.** The status target is the head commit, and the PR head is what both webhooks and polls see. Building a merge result would need a second ref that not every host exposes. Governs R21.
- **A broken pipeline file still leaves a trace.** A matching change whose pipeline file cannot be read or compiled creates a failed run that carries the diagnostics. A manual queue answers `422` instead and creates nothing. Governs R28, R29.
- **The two open webhook kinds get simple, documented checks.** `ms-git-repos` uses Basic auth with the webhook secret as the password. `generic-git` uses an `X-Signature-256` HMAC header and a minimal push payload that a `post-receive` hook can send. A repeated delivery is acknowledged with `202`. Governs R15, R16.
- **Schedules run on the leader, with no catch-up.** One replica fires schedules, so nothing fires twice. A firing missed while no leader ran is skipped, not replayed. Governs R26.
- **Webhook-mode catch-up stays open (TD-21).** `poll` and `both` modes already recover missed pushes, and `docs/git-hosts.md` recommends `both` where losing a push matters.

### Actors

- A1. **Admin:** creates and edits connections (`connections.manage`) and registers pipelines (`pipelines.manage`).
- A2. **Developer:** pushes commits and opens pull requests on the git host; queues runs by hand (`runs.queue`).
- A3. **Git host:** `github`, `gitlab`, `ms-git-repos` or a plain git server (`generic-git`). It sends webhooks, or is polled over outbound HTTPS.
- A4. **Server replica:** receives webhooks, polls hosts, processes the trigger queue, keeps its own mirrors and serves the git proxy. The leader replica also fires schedules.
- A5. **Agent:** fetches pinned commits through the git proxy with a job token (used from M8).
- A6. **Reader:** any user with `*.read` on the project; sees connections, pipelines and runs.

### Requirements

**Connections**

- R1. An admin with `connections.manage` creates, edits and deletes connections in a project. A connection has a name unique in the project and one of the kinds `github`, `gitlab`, `ms-git-repos`, `generic-git`, `registry` or `generic`. It has an `https://` URL and auth. The git kinds also carry `webhookSecret`, `triggerMode`, `pollIntervalSeconds` and `reportStatus`, with the defaults and limits in `docs/api/rest.md` (`/api/connections`). Writes are audited as `connection.create`, `connection.update` and `connection.delete`.
- R2. Auth takes a fixed shape per kind:
  - `github`, `gitlab` and `ms-git-repos`: a `token`;
  - `generic-git`: a `token`, or a `username` and `password`, or nothing for a public repository;
  - `registry`: a `username` and `password`;
  - `generic`: a `token`, or a `username` and `password`.

  Any other field, or a missing required one, is `400`.
- R3. `auth` and `webhookSecret` are encrypted at rest with `CI_MASTER_KEY` (AES-256-GCM). They are never returned, logged or written to the audit log. The server refuses to start without a valid 32-byte key. Changing a secret value is audited without the value.
- R4. Readers list the connections of the projects they can read. Each connection shows its `webhookUrl`, built from `CI_PUBLIC_URL`. It also shows a `pollState` with the last and next poll, the last result and the last error.
- R5. Deleting a connection that a pipeline uses is `409 conflict`.

**Pipelines**

- R6. An admin with `pipelines.manage` registers a pipeline in a project. A pipeline has a name, a git connection of that project, the repository path, the default branch, the YAML path and an optional `statusName`, as in `docs/api/rest.md` (Pipelines). It can also have pipeline-settings variables. A name already used in the project, or a `statusName` already used for the same host repository, is `409`. The registration is audited as `pipeline.create`. Readers list the pipelines of the projects they can read.
- R7. Pipeline-settings variables accept any name, and a queue-time value may set any name. Both rank below every YAML scope, so a variable the YAML defines keeps the YAML value (`docs/variables.md`, queue-time and pipeline-settings variables).
- R8. Registering a pipeline reads its file on the default branch, and so does every change of that branch. The read refreshes the pipeline's schedules, repository-resource triggers, pipeline-resource triggers and poll-set membership. A failed read keeps the previous rules and is shown on the pipeline.

**Mirror and pinning**

- R9. Each replica keeps one bare mirror per repository in `CI_GIT_CACHE_DIR` and fetches it with the connection's credentials. Every file the compiler reads comes from the mirror at a pinned commit.
- R10. A replica that needs a commit its mirror lacks fetches it from the host first. When the host no longer has it, the operation fails with a message that names the repository and SHA.
- R11. Compiling a run pins the pipeline's own repository and every repository resource to a commit SHA. Branch, tag and SHA refs are all accepted. The run stores the pinned SHAs and the compiled plan, and every later read for that run uses those SHAs.
- R12. The compile resolver confirms that each named pool exists. It also confirms that each environment and each connection named by a repository resource or a `connection:<kind>` step input exists in the pipeline's project with the right kind. A repository resource without `endpoint` uses the pipeline's own connection. A step input that names a git connection with `reportStatus` on, or with `triggerMode` `poll` or `both`, is a compile error (`docs/git-hosts.md`, section 7.1).

**Git proxy**

- R13. Agents fetch through `/api/agent/v1/git/{dispatchId}/{alias}.git/...` with the dispatch's job token as a bearer token (ADR 0002). The proxy accepts the token only while that dispatch is running and the dispatch belongs to a run. It serves only `upload-pack` and only the commits pinned for that alias in that run. Any other request is refused, and no object outside the pinned commits' history leaves the server.
- R14. The proxy serves from the replica's mirror and fetches a missing pinned commit first, per R10.

**Webhooks**

- R15. `POST /api/hooks/{connectionId}` verifies each delivery with the connection's secret, using a constant-time compare. It answers `401` when verification fails, when the connection is in `poll` mode, or when it has no secret. Otherwise it answers `202`. The checks per kind:

  | Kind | Check | Delivery id |
  |---|---|---|
  | `github` | `X-Hub-Signature-256` HMAC | `X-GitHub-Delivery` |
  | `gitlab` | `X-Gitlab-Token` | `Idempotency-Key`, else `X-Gitlab-Event-UUID` |
  | `ms-git-repos` | Basic auth whose password is the secret | the payload's notification `id` |
  | `generic-git` | `X-Signature-256: sha256=<hex>` HMAC of the raw body | optional `X-Delivery-Id` |
- R16. A delivery id seen in the last 10 minutes, on any replica, is answered `202` and ignored.
- R17. Push events record branch and tag changes, including deletions. Pull request events record a new pull request, a new head, ready-for-review, a new target branch, a reopen or a close. Every other event is answered `202` and records nothing. `generic-git` deliveries carry a push only, as `{"repository", "ref", "before", "after"}`, where `repository` is the path under the connection URL.

**Polling**

- R18. The poll set, each poll, the rate-limit handling and the worker cap (`CI_GIT_POLL_WORKERS`) follow `docs/git-hosts.md` sections 3.1 to 3.5. Branches and tags are listed through `git ls-remote`. Open pull requests are listed through the host API on `github`, `gitlab` and `ms-git-repos`. Polls run every `pollIntervalSeconds` with ±10 % jitter, from any replica under a lease.
- R19. The first poll of a repository records its state and starts no runs (`docs/git-hosts.md`, section 3.3). Switching between `poll` and `both` keeps the recorded state.

**Deduplication and the trigger queue**

- R20. Webhooks and polls record changes through the same per-ref state and change queue, per `docs/git-hosts.md` section 4. A change seen by both starts one run. A late delivery never moves a ref backwards. Any replica processes queued changes under a lease. A run is unique per change, pipeline and branch.
- R21. A queued change is matched against every pipeline whose own repository it touches. The pipeline file is read at the changed commit. A push is matched against `trigger` and starts an `IndividualCI` run. A pull request change is matched against `pr`, builds the head commit and starts a `PullRequest` run with the `System.PullRequest.*` variables (`docs/variables.md`).
- R22. A change to a repository named by a repository resource with a `trigger` starts a `ResourceTrigger` run of that pipeline. The rule comes from the default-branch file (R8). Its own repository is pinned to the default-branch head, and that resource is pinned to the new SHA.
- R23. Filters match as follows:
  - Patterns use `*` for any run of characters, `/` included, and `?` for one character.
  - Branch and tag names match short (`main`) or full (`refs/heads/main`).
  - An include list defaults to `*` when only `exclude` is given, and exclude wins over include.
  - A missing `trigger` or `pr` key matches every branch; `none` matches nothing.
  - A tag push starts a run only when `tags.include` matches it.
  - `pr.drafts: false` skips draft pull requests.
  - Path filters use the changed files defined in `docs/git-hosts.md` section 3.4. A run starts when at least one changed path is included and not every changed path is excluded.
- R24. With `trigger.batch: true`, a push to a branch that has an unfinished CI run of the same pipeline starts no run at once. When that run finishes, one `BatchedCI` run of the branch's newest commit starts. The default is `false`.
- R25. A pipeline resource with a `trigger` starts a `ResourceTrigger` run of the pipeline when a run of the source pipeline finishes with result `Succeeded` on a branch its filter matches. The new run is pinned to that source run. The `stages` filter applies once stage results exist (M7).
- R26. The leader fires schedules each minute:
  - Cron has five fields in UTC with the `*`, `,`, `-` and `/` operators; day of week runs 0 to 7, and both 0 and 7 are Sunday.
  - Each schedule runs on the branches its filter selects, by default the default branch.
  - `always: false` skips a firing when the branch head is the commit of that schedule's last run on that branch.
  - `batch: true` skips a firing while that schedule's previous run on that branch is unfinished.
  - Scheduled runs have `Build.Reason` = `Schedule`.
  - Firings missed while no leader ran are not replayed.
- R27. A deleted branch or tag and a closed pull request start no run. A change on a commit whose pipeline file does not exist starts no run.
- R28. A matching change whose pipeline file cannot be parsed, or that fails to compile, creates a run that is already finished with result `Failed` and carries the diagnostics.

**Manual queue and runs**

- R29. `POST /api/projects/{p}/pipelines/{id}/runs` (`runs.queue`) compiles the pipeline at the branch head and creates a `Manual` run. The body is described in `docs/api/rest.md`. The branch may be written `main` or `refs/heads/main`. Parameters are checked against the root `parameters`. A compile error, an unknown parameter or a value outside `values` answers `422` with diagnostics and creates no run. A queued run is audited as `run.queue`.
- R30. Every run has:
  - a number that increases by one per pipeline;
  - a build number from `name`;
  - status `queued`, or `completed` with result `Failed` for a run that could not be compiled (R28);
  - its reason, source branch and SHA;
  - the pinned resources, parameters and variables;
  - the compiled plan;
  - who or what requested it.

  The build number expands `$(Date:<letters>)` with `yyyy`, `MM`, `dd`, `HH`, `mm` and `ss` in UTC. `$(Rev:r)` counts runs of the same pipeline whose name, without the `Rev` token, is equal. Only `$(Build.*)` variables are allowed. A missing `name` means `$(Date:yyyyMMdd)$(Rev:.r)`. When `appendCommitMessageToRunName` is true (the default), the first line of the commit message is appended to the display name.
- R31. `GET /api/runs/{id}` returns the run, its pinned resources, parameters and plan to readers of its project, in the shape of `docs/api/rest.md` (Runs).

**Deployment and settings**

- R32. The server image contains git, which closes TD-36. `CI_GIT_CACHE_DIR` keeps the mirrors across restarts. `CI_PUBLIC_URL` and `CI_MASTER_KEY` are required at start, and `CI_GIT_POLL_WORKERS` is read. All four follow `docs/configuration.md`.

### Key Flows

- F1. **Push by webhook.**
  - **Trigger:** a developer pushes to `main`, and the host calls the webhook.
  - **Steps:** the server verifies the delivery (R15, R16) and records the change (R20). Any replica fetches the mirror, reads `pipeline.yml` at the new commit, matches `trigger` (R21, R23), compiles with pinning (R11) and creates the run (R30).
  - **Outcome:** a queued `IndividualCI` run with pinned SHAs.
- F2. **Push by poll.**
  - **Trigger:** a push to a connection in `poll` mode.
  - **Steps:** within one interval plus jitter a replica polls (R18), sees the moved branch and records it (R20). The change then follows F1 from the queue.
  - **Outcome:** the same run F1 would create.
- F3. **Pull request.**
  - **Trigger:** a developer opens a pull request against `main`, or pushes to it.
  - **Steps:** the change is recorded (R17 or R18) and matched against `pr` at the head commit (R21, R23).
  - **Outcome:** a `PullRequest` run of the head commit.
- F4. **Manual queue.**
  - **Trigger:** a developer queues `main` with a parameter.
  - **Steps:** the server compiles at the head (R29) and creates the run (R30).
  - **Outcome:** `201` with the run, or `422` with diagnostics.
- F5. **Agent checkout (exercised from M8).**
  - **Trigger:** an agent holds a running dispatch of the run.
  - **Steps:** it fetches the pinned SHA through the proxy with its job token (R13, R14).
  - **Outcome:** a real `.git` at the pinned commit; a request for any other commit is refused.

```mermaid
flowchart TB
  W[Webhook delivery] --> V{Verified and not a replay?}
  V -->|no| X[401, or 202 ignored]
  V -->|yes| R[Per-ref state: same, late or new?]
  P[Poll, any replica] --> R
  R -->|same or late| D[Nothing recorded]
  R -->|new| Q[Change queue]
  Q --> M[Fetch mirror, read pipeline file at commit]
  M --> F{Filters match?}
  F -->|no| N[No run]
  F -->|yes| C[Compile and pin SHAs]
  C -->|ok| RUN[Queued run]
  C -->|error| FAIL[Failed run with diagnostics]
  S[Leader: schedules] --> C
  U[Manual queue] --> C
  E[Upstream run finished: M7 calls] --> C
```

### Acceptance Examples

- AE1. **Covers R15, R20, R21, R30.** **Given** a `generic-git` connection to a bare repository whose `post-receive` hook posts signed deliveries, and a pipeline on it with no `trigger` key, **when** a commit is pushed to `main`, **then** a queued `IndividualCI` run exists whose `sourceSha` and pinned self SHA equal the pushed commit.
- AE2. **Covers R18, R19, R20.** **Given** a connection in `poll` mode with a 30-second interval whose first poll has run, **when** a commit is pushed, **then** a run exists within 35 seconds: one interval, its 10 % jitter and the processing time. The first poll itself started no run.
- AE3. **Covers R20.** **Given** a connection in `both` mode, **when** the webhook for commit `B` arrives and a poll later sees `B`, **then** exactly one run exists. Pushes `B` then `C` with the poll recording `C` first also give one run, of `C`.
- AE4. **Covers R23.** **Given** `trigger: {branches: {include: [release/*], exclude: [release/old-*]}}`, **when** `release/2026/q4` and `release/old-1` are pushed, **then** only `release/2026/q4` starts a run. A pushed tag `v1.0` starts none, because `tags` is absent.
- AE5. **Covers R13.** **Given** a running dispatch of a run that pinned self at `A`, **when** the agent fetches `A` with its job token, **then** the fetch succeeds. Asking for any other commit, using the token of another dispatch, or fetching after the dispatch finished is refused.
- AE6. **Covers R29.** **Given** a pipeline with a parameter `maxParallel` whose `values` are `1` and `25%`, **when** a developer queues it with `maxParallel: 50%`, **then** the answer is `422` with a diagnostic and no run exists.
- AE7. **Covers R26.** **Given** a schedule `0 2 * * *` on `main` with `always: false`, **when** it fires on two nights with no commit in between, **then** only the first firing creates a run.
- AE8. **Covers R28.** **Given** a pipeline with no `trigger` key, **when** a push changes `pipeline.yml` to invalid YAML, **then** a finished `Failed` run carries the parse diagnostic.

### Success Criteria

- The roadmap acceptance holds and runs in `make test`:
  - a push to a local bare repository creates a run with pinned SHAs;
  - in `poll` mode with no inbound path, a push starts a run within one interval plus jitter;
  - a change seen by webhook and poll starts one run;
  - the first poll starts no run.
- Concurrent replicas processing the same change, or polling the same repository, never create two runs for one change and pipeline.
- A git client fetching through the proxy gets exactly the pinned commits and nothing else, checked with a real `git` client.
- The RBAC matrix covers every new `/api` route. `make test` (with the database), `make lint`, `make cross` and the server image build all pass.

### Scope Boundaries

- Deferred for later:
  - Dispatching runs, finishing them, and calling the batch and pipeline-resource start (M7). Before M7, these paths are exercised only by tests that finish a run.
  - Posting commit and pull request statuses, the status outbox and `gitStatus` (M7, ADR 0009).
  - `pr.autoCancel`, and whether closing a pull request cancels its run (M7, which owns cancel).
  - Checkout steps, submodule URL rewriting, `fetchDepth` and the agent side of the proxy (M8).
  - Redeploy and keeping redeployed SHAs available (M9).
  - Run lists, pipeline edit (`PATCH`), the pipeline parameters form endpoint, `lastRun` and failing-pipeline queries (M14, `docs/web-ui.md` A-items).
  - Variable groups and secret handling for fork pull requests (their milestone).
  - Git and poll metrics and alerts (`docs/git-hosts.md` section 10).
  - Webhook-mode catch-up after downtime (TD-21).
  - Connection kinds that later tasks name, such as `cloud`, `ssh` and `winrm`.
- Not part of this work:
  - SSH git URLs and git LFS.
  - Rotating `CI_MASTER_KEY`.
  - Mirror garbage collection and size limits.
  - Pull requests from forks on `ms-git-repos` (TD-31).
- Considered and not built:
  - Routing each dispatch to the replica that pinned it: needs sticky routing the deployment lacks.
  - A shared mirror volume across replicas: needs a network filesystem, and git locking over it is fragile.
  - Building pull request merge results: needs a merge ref not every host exposes.
  - Out-of-order pull request deliveries ordered by the host's `updated_at`: a stale draft or target state is corrected by the next sighting, and the head is guarded by the `check` path. Build it if mis-ordered pull request runs show up in practice.
  - Backing off polls after repeated `401` or `403`: the error shows on `pollState`, and the cost is one call per interval. Build it if a host locks out tokens for repeated failures.
  - Cycle detection for pipeline-resource triggers: a loop is visible at once in the run list and stops when either trigger is removed. Build it if loops occur.
  - GitLab signed webhooks (`webhook-signature`): `X-Gitlab-Token` works on every supported GitLab version. Add them when token-only verification is retired.
  - A `LISTEN ci_trigger` connection: the 1 s idle check costs a few indexed queries per second per replica (KTD10). Add it if pickup latency matters.
  - Keeping a push whose webhook is in flight while the first poll takes its baseline in `both` mode: that baseline can absorb it, and it is not built. The window is seconds, and only when polling is switched on. `docs/git-hosts.md` section 3.3 says so. Build it if pushes go missing at switch-over.
  - Checking that a delivered branch SHA is the fetched branch head or its ancestor: only a holder of the webhook secret can send it. Add it if webhook secrets travel through untrusted proxies.
  - A cap on concurrent webhook reads: header-verified kinds are refused before their body is read. Add one if the webhook path is attacked.

### Dependencies / Assumptions

- M3's compiler is in place: `Compile` takes a context, a file source and a resolver, and returns the plan, the parsed triggers and the diagnostics. `ReadTriggers` reads trigger rules from a file that fails to compile.
- M4's route table, gates, audit log and seeded permissions (`connections.manage`, `pipelines.manage`, `runs.queue`) are in place. So are the audit events `connection.*`, `pipeline.create` and `run.queue` in `docs/rbac.md`.
- M5's dispatches and job tokens are in place. A dispatch has no link to a run yet, so the proxy requires one (R13).
- The advisory-lock leader from M5 runs the schedule firing next to the watchdog.
- `deploy/docker-compose.yml` already sets `CI_PUBLIC_URL` and `CI_MASTER_KEY` and mounts a `git-cache` volume. The server reads none of these yet.
- The git CLI with protocol v2 is available in the build and runtime images. No Go git or cron library is added.
- Hosts keep a commit fetchable while a branch, tag or pull request refers to it. A force-pushed commit that a host has dropped cannot be fetched by a replica that lacks it (R10).

### Sources / Research

- `docs/roadmap.md` (M6), `docs/git-hosts.md` (sections 1 to 4, 7.1, 9 and 11), and `docs/api/rest.md` (Pipelines, Runs, `/api/connections`, Webhooks, Open items).
- `docs/security.md` (webhook verification, job token), `docs/configuration.md` (`CI_PUBLIC_URL`, `CI_MASTER_KEY`, `CI_GIT_CACHE_DIR`, `CI_GIT_POLL_WORKERS`), and `docs/rbac.md` (permissions and audit events).
- `docs/yaml-reference.md` (`name`, `trigger`, `pr`, `schedules`, repository and pipeline resources) and `docs/variables.md` (`Build.Reason`, `System.PullRequest.*`, queue-time variables).
- `docs/adr/0002-git-creds-job-token-proxy.md` (proxy, open per-replica item) and `docs/adr/0010-poll-git-hosts-for-triggers.md`.
- `docs/architecture.md` (cron runner on the leader, the trigger path) and `docs/tech-debt.md` (TD-08, TD-21, TD-28, TD-31, TD-36).
- M3 code: `internal/server/compiler/context.go` (`Context`, `Resolver`), `internal/server/compiler/compiler.go` (`Result`), `internal/pipeline/schema/triggers.go` (`Triggers`, `ReadTriggers`) and `internal/pipeline/ytree/source.go` (`FileSource`).
- M4 and M5 code: `internal/server/api/server.go` (route tables), `internal/server/api/agentapi.go` (agent routes), `migrations/0002_agents.sql` (dispatches) and `internal/server/leader/leader.go`.
- Task manifests with `connection:<kind>` inputs, for example `internal/server/tasks/manifests/ComposeServices.yaml`.

---

## Planning Contract

Product Contract preservation: changed R15, R20 and R30, with the first Key Decision. R15: the `gitlab` delivery id is now `Idempotency-Key`, falling back to `X-Gitlab-Event-UUID`, because GitLab keeps `Idempotency-Key` stable across retries and manual resends. R20: a run is unique per change, pipeline and branch, because one schedule firing builds several branches. R30 and the Key Decision: a run that could not be compiled is created finished, as R28 already required. Everything else is unchanged. The three planning questions are resolved by KTD18 (test git host over HTTPS), KTD16 (proxy enforcement) and KTD18 (fake host APIs), so that list is removed. Gaps found by flow analysis are recorded as KTDs and as assumptions AS1-AS16, not as edits to the requirements.

### Key Technical Decisions

- KTD1. **Packages follow `docs/architecture.md`.**
  - `internal/server/secrets`: the AES-256-GCM sealer.
  - `internal/server/gitprovider`: the mirror (`mirror.go`), the per-kind host code (`kinds.go` and one file per kind), change recording (`record.go`) and the poller (`poller.go`).
  - `internal/server/gitprovider/gittest`: the test git host (KTD18).
  - `internal/server/gitproxy`: the agent git proxy.
  - `internal/server/runs`: the file source, the resolver, run creation, run names, the trigger queue worker and `Finished`.
  - `internal/server/cronrunner`: the cron parser and the leader's minute loop.
  - `internal/server/compiler/match.go`: the branch, tag and path filter matching.
  - Only `gitprovider/kinds.go` may name a host product; the brand lint exempts that one file.
- KTD2. **One forward migration, `migrations/0003_git.sql`.**
  - New tables: `connections`, `repositories`, `pipelines`, `pipeline_rules`, `repo_poll_state`, `repo_refs`, `trigger_events`, `webhook_deliveries`, `runs`, `run_name_counters`, `schedule_state`.
  - No table holds pending batches: `runs` and `repo_refs` already tell whether a batch waits (KTD12).
  - `dispatches` gains a nullable `run_id` and an index on `job_token_hash`.
  - `connections` carries `rate_limited_until`: a host rate limit applies to the token, so every repository of the connection waits.
  - `runs.status` is `queued`, `running` or `completed`; `result` is null until completed.
  - The migration adds no permission, so the seeded grants and `docs/rbac.md` keep their counts.
  - `store/migrate_test.go` gains the new tables.
- KTD3. **`config.Load` reads `CI_PUBLIC_URL`, `CI_MASTER_KEY`, `CI_GIT_CACHE_DIR` and `CI_GIT_POLL_WORKERS`; only `serve` requires the first two.**
  - `migrate` and `bootstrap-admin` share `Load` and never need the key, so a serve-only check reports the missing values.
  - `CI_PUBLIC_URL` must be an absolute `http` or `https` URL.
  - `CI_MASTER_KEY` must decode from base64 to 32 bytes. No error message quotes it.
  - `CI_GIT_POLL_WORKERS` is an integer from 1 to 64.
  - Each replica runs 2 trigger queue workers. That number is an `Options` field, not a new variable.
- KTD4. **A sealed value is one version byte, a 12-byte random nonce and the GCM ciphertext.** The additional data is a purpose string (`connection.auth`, `connection.webhookSecret`), so one sealed column cannot be pasted into the other. `auth` is sealed as the JSON of its fields.
- KTD5. **The server image moves from `scratch` to `debian:trixie-slim` with `git` and `ca-certificates`.**
  - It is the same Debian release and git 2.47 as the `golang:1.27` test image, so tests and production run the same git.
  - The image creates `/var/lib/ci/git` owned by uid 65532, so a fresh `git-cache` volume is writable.
  - The server finds `git-http-backend` through `git --exec-path` at start.
  - This closes TD-36.
- KTD6. **Every git command gets its credentials from the environment only.**
  - The connection's auth header goes through `GIT_CONFIG_COUNT` as `http.extraHeader`, never through arguments or URLs. The same entries set `credential.helper` to empty and `protocol.version=2`.
  - `GIT_TERMINAL_PROMPT=0`, `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null` keep host configuration out.
  - Header per kind:
    - `github`: Basic `x-access-token:<token>`.
    - `gitlab`: Basic `oauth2:<token>`.
    - `ms-git-repos`: Basic with an empty user name and the token.
    - `generic-git`: Bearer `<token>`, or Basic with the user name and password, or no header (AS13).
  - Each command runs under a context timeout. Its stderr is scrubbed of URL user info before it reaches a log or an error.
  - Untrusted values are checked before they reach git. A SHA from YAML, an API body or a payload must be 40 lowercase hex characters. A ref must start with `refs/` after normalization, pass git's ref-name rules, and have no component that starts with `-`. A repository path may not be empty or start with `/`, and may not contain `..`, a backslash, `@`, `?`, `#` or a scheme. The clone URL is built with `url.JoinPath` and must keep the connection's host. Every command puts `--end-of-options` before revisions and paths.
- KTD7. **A mirror is `<CI_GIT_CACHE_DIR>/<repositoryId>.git`, created with `git init --bare`, with `gc.auto=0`.**
  - With `gc.auto=0`, git never deletes the objects of a pinned commit. The mirrors grow without bound (TD-41).
  - A fetch takes `+refs/heads/*:refs/heads/*` and `+refs/tags/*:refs/tags/*` with `--prune`. A pull request head is fetched only on demand, into `refs/ci/pr/<n>`, from:
    - `refs/pull/<n>/head` on `github`;
    - `refs/merge-requests/<n>/head` on `gitlab`;
    - the source branch on `ms-git-repos`, which documents no head ref.
  - A commit the mirror lacks is looked for in this order:
    1. fetch the branches and tags;
    2. fetch the run's pull request ref, when the run builds one;
    3. fetch the SHA directly;
    4. fail with an error that names the repository and the SHA (R10).
  - Fetches of one repository are serialized by a per-replica lock. Reads run alongside them.
- KTD8. **A repository belongs to one connection and is identified by its `path_key`: the path without `.git` or slashes at either end, lowercased except on `generic-git`.**
  - `repositories` is unique on (`connection_id`, `path_key`). Its `repo_refs`, `repo_poll_state` and mirror belong to that connection alone, so one connection's token never fetches commits that another connection's runs then serve.
  - A webhook delivery looks up only the delivering connection's repositories. A payload naming any other path is answered `202` and records nothing.
  - `Platform/App` and `platform/app` are one repository on the hosts that ignore case.
  - `pipelines.status_key` holds the lowercase connection host, the `path_key` and the lowercase effective `statusName`, and is unique. It is set only on reporting kinds (`github`, `gitlab`, `ms-git-repos`), so two projects that reach one host repository through two connections still collide (R6). A connection URL change recomputes it (KTD17).
- KTD9. **Recording follows `docs/git-hosts.md` section 4, with the late-delivery check replaced by asking the host.**
  - **Webhook branch or tag change.** It is recorded when its `before` equals the stored SHA, or when no row exists, or when the row is deleted and `before` is zero. Otherwise it is ambiguous: it may be late, a force push or a recreate. The receiver then queues a `check` work item and changes nothing. The worker runs `git ls-remote <url> <ref>` and records what the host holds now.
  - **Webhook pull request change.** It carries the whole state: head, draft flag, target, open or closed. A change of the head is recorded only when its `before` equals the stored head, or when no open row exists. Any other head change, including one from a delivery without `before`, queues a `check` that reads the host's pull request ref (KTD7). A delivery whose head equals the stored head is recorded as is.
  - **Poll and check readings.** Each takes the database time before it asks the host. It is dropped when the locked `repo_refs` row was updated after that time. A webhook that landed during the poll therefore wins, and a reading can never move a ref backwards. This covers a pull request missing from the poll's list (closed) and the baseline write too.
  - **New rows.** A row that the lock step inserts has no state and no `updated_at` until something is recorded, so the drop rule never fires on it.
  - **A dropped check.** A `check` reading that is dropped and differs from the stored state queues another `check`, so the stored state always ends at the host's head.
  - **Tags.** Tags are compared by the ref's raw target, which is what both `ls-remote` and push payloads report. The worker peels a tag to its commit for pinning and `Build.SourceVersion`.
  - **Delivery ids.** The delivery id is inserted in the same transaction as the `repo_refs` and `trigger_events` writes. A failed delivery can then be redelivered within the 10-minute window.
- KTD10. **`trigger_events` is one work queue with five kinds:**
  - `ref`: a recorded change;
  - `check`: an ambiguous delivery to resolve;
  - `refresh`: read the default-branch rules of one pipeline;
  - `schedule`: a cron firing;
  - `run_finished`: a run reached a final status.

  How workers run it:
  - Workers claim one row with `FOR UPDATE SKIP LOCKED` and a 2-minute lease, and renew the lease during long work.
  - An idle worker checks again after 1 s. A webhook or a poll that records a change wakes the workers of its replica at once through a channel. This replaces the `LISTEN ci_trigger` connection in ADR 0014, so each replica keeps two database connections outside the pool.
  - A `ref`, `schedule` or `run_finished` event commits each pipeline's run on its own. A run is unique on (`trigger_event_id`, `pipeline_id`, `source_branch`), so a retry creates nothing twice, and one schedule firing still builds each branch it selects.
  - A failure to fetch the event's own repository is retried with backoff, up to 10 attempts. After that, each undecided pipeline gets a failed run that names the error, so nothing is dropped silently.
  - A `check` has no pipeline to fail, so it retries with no attempt cap, staying at the longest backoff step until the host answers.
  - A problem inside one pipeline becomes that pipeline's failed run (R28) and never blocks the others: a pin failure, a missing pool or an unreadable template.
  - `dedup_key` is unique, so a schedule minute is queued once across leader changes (KTD15).
- KTD11. **Rules are read from the default branch's current SHA in `repo_refs`, not from the event's SHA.**
  - A rules refresh that is already at that SHA is skipped. The rules are written only while the default branch's `repo_refs` row, read `FOR SHARE` in the writing transaction, still holds the SHA the refresh read; otherwise the refresh starts again at the current SHA. Two refreshes in either order therefore end on the newest file.
  - When no `repo_refs` row exists yet for the default branch (a new pipeline, or a baseline that queued no event), the refresh uses the head of the freshly fetched mirror and records no sighting.
  - A missing pipeline file clears the rules. A file that does not parse keeps the previous rules and stores the error (R8).
  - After each refresh, and after each connection change, the poll set is recomputed in SQL (`docs/git-hosts.md` section 3.1). A repository that enters the poll set starts unbaselined.
  - `schema.Triggers` gains the name and endpoint of each repository resource that has a `trigger`. These must be literals: a `${{ }}` there is a diagnostic, because the poll set must be known without compiling.
- KTD12. **Matching adds these local rules to R21-R27:**
  - **Pull requests.**
    - A change of only the draft flag starts a run only when it becomes ready and `drafts` is `false`.
    - A change to draft starts no run.
    - A new target and a reopen each start a run.
    - A closed pull request starts nothing.
  - **Repository resources.**
    - A resource trigger on the pipeline's own repository is ignored with a warning; `trigger` and `pr` govern that repository.
    - Two aliases on one changed repository give one run, with both pinned.
    - Resource triggers ignore pull requests.
  - **Batch.**
    - Only unfinished `IndividualCI` and `BatchedCI` runs of the branch count.
    - The check runs after the `pipelines` row lock that numbering takes, so two events cannot both start a run.
    - `run_finished` takes the same row lock, then releases on any final result. A batch waits when the branch's newest SHA in `repo_refs` differs from the finished run's SHA and no run of that SHA exists. The release reads and matches the file again at that SHA and creates one `BatchedCI` run.
  - **Pipeline resources.**
    - A `run_finished` with result `Succeeded` matches pipeline triggers by source pipeline, project and branch.
    - A trigger with `stages` or `tags` is not met in M6, because runs carry neither stage results nor tags yet (AS9).
  - **Missing file.** A missing file at the commit is checked before compiling, so it starts no run (R27).
- KTD13. **Every run is created by `runs.Create`, inside one transaction per run.**
  1. Lock the `pipelines` row and take `run_counter + 1`.
  2. Upsert the `run_name_counters` row for `$(Rev)`.
  3. Insert the run.
  4. Write the audit row for a manual run.

  The run's fields:
  - The display name is the build number plus the commit message's first line (`appendCommitMessageToRunName`). It is capped at 255 characters with control characters removed.
  - A run that failed to compile has no plan. It gets the default build number format and stores `diagnostics`.
  - `requested_by_user_id` is set for manual runs. `requested_for` is the user's name for manual runs, and the built commit's author for every other run (AS2).
  - A pull request run stores `pull_request` (number, source, target, `isFork`). Its `Build.SourceBranch` is `refs/pull/<n>/head` on every host (AS1).
  - Queue-time variables are stored and are not returned by `GET`. A predefined variable wins over a queue-time value of the same name, so a request cannot spoof `Build.*` (R7).
- KTD14. **The resolver pins through the mirror, and the schema checker learns environments and connections.**
  - `Pin` resolves branches, tags and SHAs after an on-demand fetch.
  - A repository-resource trigger passes an override, so that resource gets the new SHA. Its recorded `ref` is replaced by the triggering ref after compile.
  - `schema.Checker` gains `EnvironmentExists` and a connection check that returns missing, wrong kind or forbidden (R12). The compiler test fake gains both.
  - A pipeline resource with no `version` is pinned to the newest `Succeeded` run of its source on the matching branch, when one exists. One with `tags` pins no run, because runs carry no tags in M6.
- KTD15. **Cron is a small hand-written parser with five fields, UTC, Vixie semantics.**
  - When both day-of-month and day-of-week are restricted, either one matching fires the schedule (AS10).
  - The leader's loop reads the minute from the database clock. Within one leadership term it evaluates every minute since its last pass.
  - For each matching schedule it inserts a `schedule` event with `dedup_key` = pipeline, schedule key and minute, using `ON CONFLICT DO NOTHING`.
  - A worker expands the branches and, after the `pipelines` row lock, applies `always` and `batch` through `schedule_state`. It writes `schedule_state` in the run's transaction, so two firings processed together give one run. The leader itself never touches git.
  - The schedule key hashes cron, branches, display name and list position.
  - An invalid cron is a diagnostic on that schedule only.
- KTD16. **The proxy denies by default.**
  - **Route.** It is `/api/agent/v1/git/{dispatchId}/{repo}/{rest...}`, because ServeMux cannot match `{alias}.git`. `{repo}` must end in `.git`.
  - **Auth.** `Authorization` must carry a `jt_` token, with the scheme matched ignoring case. The token must match a dispatch that is `running`, has that id and has a run. Anything else is `401`. An alias the run did not pin is `404`.
  - **Requests.** Only two pass, and both need `Git-Protocol: version=2`:
    - `GET info/refs?service=git-upload-pack`;
    - `POST git-upload-pack`.
  - **Body.** It is read whole, gzip inflated, and capped at 10 MiB, then parsed as pkt-lines.
    - `command=ls-refs` is answered locally with `0000`.
    - `command=fetch` passes only these argument lines:
      - `want <40 lowercase hex>`, for pinned SHAs only, at least one;
      - `have`, `done`, `thin-pack`, `ofs-delta`, `no-progress`, `wait-for-done`, `sideband-all`;
      - `deepen <n>` with a plain decimal from 1 to 99,999,999;
      - `shallow <oid>`.
    - `include-tag` is removed from the request.
    - Every other command, capability (except `agent`, `object-format=sha1`, `session-id`) and argument is `400`, including `want-ref`, `filter`, `deepen-relative`, `deepen-since`, `deepen-not` and `packfile-uris`.
  - **Hand-off to git.** The checked body goes to `git http-backend` through `net/http/cgi`:
    - on a cloned request with a fixed `ContentLength`, no transfer encoding, and no `Content-Encoding`, `Authorization` or `Cookie` header;
    - with `GIT_PROJECT_ROOT`, `GIT_HTTP_EXPORT_ALL=1`, `GIT_PROTOCOL=version=2` and `GIT_CONFIG_NOSYSTEM=1`;
    - with config entries `http.getanyfile=false`, `http.receivepack=false` and `http.uploadarchive=false`.
  - **Missing commit.** A pinned commit the host has dropped is `404` with a message that names the repository and the SHA (R10).
  - `uploadpack.allowAnySHA1InWant` is not set: protocol v2 ignores it, so the proxy is the only control.
- KTD17. **REST shapes.**
  - **Connections.** Routes are `GET`, `POST`, `PATCH /{id}` and `DELETE /{id}` under `/api/connections`. `PATCH` keeps an omitted `auth` or `webhookSecret`; `webhookSecret: null` clears it. `kind` and `project` cannot change. A URL change must carry `auth` (else `400`), so a stored token is never sent to a new host. It marks the connection's repositories unbaselined (AS7) and recomputes their pipelines' `status_key` in the same transaction, answering `409` on a collision.
  - **Pipelines.** `GET` and `POST /api/projects/{p}/pipelines`.
  - **Runs.** `POST /api/projects/{p}/pipelines/{id}/runs` queues a run. `GET /api/runs/{id}` reads one.
  - **Webhooks.** `POST /api/hooks/{connectionId}` is registered outside both route tables, like `/download/`, because the user gate demands `X-Requested-With`. Kinds verified by a header alone (`gitlab`, `ms-git-repos`) are checked before the body is read. It answers:
    - `202` for an ignored event;
    - `401` for a failed check, an unknown connection or a non-git kind (AS11);
    - `413` for a body over 25 MiB;
    - `503` for an internal error, never `500`, because one host suspends a subscription after other error codes.
  - **New errors.** `422 unprocessable` carries `diagnostics`. `502 bad_gateway` means the git host could not be reached while queueing.
  - `pollState` is a summary over the connection's repositories (AS8).
- KTD18. **Tests use real git against a local HTTPS host.**
  - `gitprovider/gittest` creates bare repositories with the git CLI. It serves them through `httptest.NewTLSServer` and `git http-backend`, and checks the auth header. Commits made with a fixed author and date give stable SHAs.
  - The mirror and the API clients take the test server's CA through an option. Production never sets it.
  - Host pull request APIs are faked with `httptest` servers that serve pages, `ETag`, `Link` or `x-next-page`, and rate-limit headers.
  - Webhook payloads are hand-written fixtures in `testdata`. They carry no third-party CI product name; for example, `publisherId` is left out.
- KTD19. **Pull requests from forks build and are flagged.** The run's `pull_request.isFork` and `System.PullRequest.IsFork` say so. The secret and dispatch policy for such runs belongs to M7, before anything executes, so the roadmap gains that item (AS14).

### Assumptions

These are planning bets from the flow analysis and host research. They make the requirements more precise without changing scope; the units build them.

- AS1. A pull request run's `Build.SourceBranch` and pinned self ref are `refs/pull/<n>/head` on every host. `System.PullRequest.SourceBranch` keeps the real source branch. A compile-time `eq(variables['Build.SourceBranch'], 'refs/heads/main')` is never true in a pull request run.
- AS2. `Build.RequestedFor` and `Build.RequestedForEmail` are the queuing user for a manual run, and the built commit's author for every other run.
- AS3. Registering a pipeline checks the repository and default branch with `git ls-remote` in the request. An unreachable repository or a missing branch is `422`. It then queues a `refresh` event, so a missing or broken pipeline file still gives `201`, with the rule error shown on the pipeline.
- AS4. The queue body's `branch` defaults to the default branch and accepts `main` or `refs/heads/main`. Tags and SHAs are `422` in M6.
- AS5. Queue-time parameter values may be any JSON value. Scalars become their text, and lists and objects become JSON, before reaching the compiler.
- AS6. A connection is in use when a pipeline is registered on it, or when a pipeline's rules name one of its repositories in a repository trigger. Step inputs and runs do not count.
- AS7. Changing a connection's URL keeps `repo_refs` but marks its repositories unbaselined, so the next poll takes a new baseline instead of building the whole history.
- AS8. `pollState` shows:
  - the oldest `lastPollAt`;
  - the earliest `nextPollAt`;
  - the worst `lastResult`, one of `changed`, `unchanged`, `baseline`, `rate_limited`, `error`;
  - the newest `lastError`, prefixed with the repository path.
- AS9. A pipeline trigger with a `stages` or `tags` filter does not fire in M6. M7 adds the stage check, and the milestone that adds run tags adds the tag check.
- AS10. A cron with both day-of-month and day-of-week restricted fires when either matches, as in Vixie cron.
- AS11. A webhook for an unknown connection id, or for a `registry` or `generic` connection, answers `401`, so the endpoint does not reveal which ids exist.
- AS12. The webhook body limit is 25 MiB, the largest payload any supported host sends.
- AS13. A `generic-git` token is sent as `Authorization: Bearer`. Servers that need Basic auth use `username` and `password`.
- AS14. A pull request from a fork compiles and creates a run like any other, flagged as a fork (KTD19). `ms-git-repos` fork pull requests stay skipped, by webhook as well as by poll (TD-31).
- AS15. A pipeline-resource trigger run builds the source run's branch and SHA when both pipelines use the same repository. Otherwise it builds the default-branch head.
- AS16. `Build.Repository.Provider` is the connection kind, except `git` for `generic-git`.

### Research That Shaped These Decisions

- git v2.47 `upload-pack.c`, `serve.c` and `http-backend.c`, and `gitprotocol-v2`: in protocol v2 any object is fetchable by SHA, `uploadpack.allow*SHA1InWant` does not apply, and `shallow` plus an infinite or relative `deepen` adds parents of any commit as wants (KTD16). `http.getanyfile` defaults to true (KTD16).
- Go `net/http/cgi` (`host.go`): chunked request bodies are refused, every request header becomes an `HTTP_*` variable, and the host environment is not inherited (KTD16).
- Host webhook docs: GitHub caps payloads at 25 MB and expects an answer within 10 s; GitLab's `Idempotency-Key` is stable across resends; one host suspends a subscription after error codes other than 408, 502, 503 and 504 (KTD9, KTD17, R15).
- Host ref docs: GitHub `refs/pull/<n>/head`, GitLab `refs/merge-requests/<iid>/head` (deleted 14 days after close), and no documented head ref on `ms-git-repos` (KTD7).
- `golang:1.27` is Debian 13 with git 2.47.3 and `/usr/lib/git-core/git-http-backend` (KTD5, KTD18).

### High-Level Technical Design

```mermaid
flowchart TB
  subgraph Replica[Every replica]
    H[POST /api/hooks/id] --> REC[gitprovider.Record: lock repo_refs row]
    PL[Poller workers] -->|ls-remote, PR list| REC
    REC -->|new state| Q[(trigger_events)]
    H -->|ambiguous| Q
    W[Queue workers] -->|claim SKIP LOCKED| Q
    W --> K{kind}
    K -->|check| LS[ls-remote ref] --> REC
    K -->|refresh| RU[pipeline_rules + poll set]
    K -->|ref / schedule / run_finished| MT[match filters]
    MT --> CR[runs.Create: compile, pin, number]
    MAN[POST .../runs] --> CR
    CR --> R[(runs)]
    PX[gitproxy] -->|job token, want allow-list| HB[git http-backend CGI]
    MR[(mirror per repository)] --- LS
    MR --- CR
    MR --- HB
  end
  subgraph Leader[Leader only]
    CRON[cronrunner each minute] -->|dedup_key| Q
  end
  M7[M7: run completes] -.->|runs.Finished in same tx| Q
```

Recording one sighting (KTD9):

```mermaid
flowchart TB
  S[Sighting: webhook, poll or check] --> L[Lock repo_refs row, insert if absent]
  L --> SAME{Same state?}
  SAME -->|yes| N[Nothing]
  SAME -->|no| SRC{Source}
  SRC -->|poll or check| T{Row updated after the reading started?}
  T -->|yes: a poll| N
  T -->|no| REC[Store state, insert ref event]
  SRC -->|webhook| B{Head unchanged, before equal to stored, no open row, or zero before on a deleted row?}
  B -->|yes| REC
  B -->|no| CHK[Insert check event; state unchanged]
  T -->|yes: a check| CHK
```

The proxy's request check, as directional pseudo-code:

```text
parse pkt-lines -> command, capabilities, args
command == ls-refs  -> reply "0000"
command != fetch    -> 400
for each arg:
  want <oid>     -> oid in pinned set, else 403
  deepen <n>     -> decimal 1..99999999, else 400
  include-tag    -> drop
  have|done|thin-pack|ofs-delta|no-progress|wait-for-done|sideband-all|shallow <oid> -> keep
  anything else  -> 400
no want -> 400
```

### Output Structure

```text
internal/server/secrets/        secrets.go, secrets_test.go
internal/server/gitprovider/    mirror.go, kinds.go, github.go, gitlab.go, msgit.go, genericgit.go,
                                record.go, poller.go, testdata/, *_test.go
internal/server/gitprovider/gittest/  gittest.go
internal/server/gitproxy/       proxy.go, pktline.go, proxy_test.go, pktline_test.go
internal/server/runs/           source.go, resolver.go, create.go, name.go, worker.go, finished.go, *_test.go
internal/server/cronrunner/     cron.go, runner.go, *_test.go
internal/server/compiler/       match.go, match_test.go
migrations/                     0003_git.sql
```

### Sequencing

U1, U2, U3, U4 and U6 have no dependencies on each other. U5 needs U1, U2, U3 and U4. U7 needs U1, U2, U3, U4 and U6. U8 needs U5 and U7. U9 needs U2 and U6. U10 needs U1, U2 and U7. U11 needs U1, U2, U3 and U4. U12 wires everything. U13 needs U12. U14 closes the milestone.

### System-Wide Impact

- **Trust boundaries.** Two new unauthenticated or non-user entry points: the webhook endpoint (verified per kind) and the git proxy (job token). Both sit outside the RBAC route tables; tests cover each refusal.
- **Secrets.** `auth` and `webhookSecret` are sealed. `secretKeys` in `internal/server/store/audit.go` gains `auth` and `webhookSecret`, and `docs/rbac.md` lists them.
- **Database connections.** Unchanged at two outside the pool per replica (KTD10).
- **Leader.** The leader's `fn` now runs the watchdog and the cron loop side by side and returns when both stop.
- **Server image.** Grows by a Debian base and git (KTD5); the TD-36 shortcut comment goes.
- **Disk.** Each replica needs `CI_GIT_CACHE_DIR` sized for every connected repository; mirrors never shrink (TD-41).
- **M7 hand-off.** M7 must call `runs.Finished` in the transaction that sets a run's final status. It must apply the fork policy before dispatch, including which repositories a fork run may pin. It must check again at job placement that step-input connections neither poll nor report, and add the stage check for pipeline triggers. The roadmap's M7 section lists these.
- **M9 hand-off.** A pipeline resource may name another project's pipeline in M6. M9 must decide who may download that project's artifacts before `download` trusts such a pin. The roadmap's M9 section lists it.

### Risks

| Risk | Mitigation |
|---|---|
| A crafted fetch request gets history outside the pinned commits | Deny-by-default argument list (KTD16). Tests with the real `git` client and hand-built request bodies cover `deepen 2147483647` with `shallow`, `deepen-relative`, `filter`, `want-ref`, `object-info` and unpinned wants. |
| `http-backend` serves raw repository files | Only two routes pass, and `http.getanyfile=false` is set (KTD16). A test requests `/HEAD` and `/objects/info/packs`. |
| Host payload fields differ from the fixtures | Fixtures follow the hosts' documented payloads. The `generic-git` path runs end to end against real git. |
| Long fetches hold a webhook past the host's timeout | The receiver never fetches; ambiguous deliveries go to the queue (KTD9). |
| A slow compile outlives the 2-minute event lease | Workers renew the lease while they work. A run is unique per event and pipeline, so a takeover creates nothing twice. |
| The acceptance tests depend on wall-clock timing | Only the poll test waits for a real 30-second interval. The other tests drive the queue and the poller directly with short options. |

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Settings, sealer and server image | `internal/server/config/config.go`, `internal/server/secrets/secrets.go`, `deploy/server.Dockerfile` | none |
| U2 | Schema and store | `migrations/0003_git.sql`, `internal/server/store/{connections,pipelines,refs,events,runs}.go` | none |
| U3 | Git mirror and test git host | `internal/server/gitprovider/mirror.go`, `internal/server/gitprovider/gittest/gittest.go` | none |
| U4 | Host kinds: auth, webhooks, pull request lists | `internal/server/gitprovider/{kinds,github,gitlab,msgit,genericgit}.go` | none |
| U5 | Recording, webhook endpoint and poller | `internal/server/gitprovider/{record,poller}.go`, `internal/server/api/hooks.go` | U1, U2, U3, U4 |
| U6 | Filters, cron and run names | `internal/server/compiler/match.go`, `internal/server/cronrunner/cron.go`, `internal/server/runs/name.go` | none |
| U7 | Resolver, file source and run creation | `internal/server/runs/{source,resolver,create}.go`, `internal/pipeline/schema/*` | U1, U2, U3, U4, U6 |
| U8 | Trigger queue worker and `Finished` | `internal/server/runs/{worker,finished}.go` | U5, U7 |
| U9 | Cron runner on the leader | `internal/server/cronrunner/runner.go` | U2, U6 |
| U10 | REST routes | `internal/server/api/{connections,pipelines,runs}.go`, `errors.go`, `matrix_test.go` | U1, U2, U7 |
| U11 | Git proxy | `internal/server/gitproxy/*` | U1, U2, U3, U4 |
| U12 | Server wiring and housekeeping | `internal/server/cli/serve.go`, `internal/server/api/server.go` | U1-U11 |
| U13 | Roadmap acceptance tests | `internal/server/cli/git_e2e_test.go` | U12 |
| U14 | Documentation | `docs/git-hosts.md`, `docs/api/*.md`, `docs/configuration.md`, `docs/security.md`, ADRs | U1-U13 |

### U1. Settings, sealer and server image

- **Goal:** the server reads its four git settings, can seal and open secrets, and ships an image with git and a writable mirror folder.
- **Requirements:** R3, R32.
- **Dependencies:** none.
- **Files:**
  - `internal/server/config/config.go`, `internal/server/config/config_test.go`
  - `internal/server/secrets/secrets.go`, `internal/server/secrets/secrets_test.go`
  - `deploy/server.Dockerfile`, `deploy/docker-compose.yml` (comments only if needed)
  - `internal/server/cli/cli_test.go`, `serve_test.go`, `agent_e2e_test.go` (env maps gain the two serve settings)
- **Approach:**
  1. Extend `Config` and `Load` per KTD3. Add a serve-only check used by `serve`.
  2. Write `secrets.New(key)`, `Seal(purpose, plain)` and `Open(purpose, sealed)` per KTD4.
  3. Rebase the runtime stage per KTD5 and delete the TD-36 shortcut comment.
- **Patterns to follow:** `config.Load` error gathering and `or(v, def)`; `TestErrors` substring table; the M5 `/usr/share/ci/agents` copy step in the Dockerfile.
- **Test scenarios:**
  - Defaults: `CI_GIT_CACHE_DIR` is `/var/lib/ci/git` and `CI_GIT_POLL_WORKERS` is 4.
  - `CI_GIT_POLL_WORKERS` of `0`, `65` or `x` is an error naming the variable.
  - The serve check reports a missing `CI_PUBLIC_URL`, a relative URL, a missing key, a key that is not base64, and a key of 31 bytes. No error text contains the key value.
  - `migrate` and `bootstrap-admin` still run without either variable.
  - Seal then open returns the input. Opening with another purpose, a flipped byte, or an unknown version byte fails. Two seals of one value differ.
- **Verification:** config and secrets tests pass; the image builds, runs `git --version`, and `/var/lib/ci/git` is owned by 65532.

### U2. Schema and store

- **Goal:** the tables of KTD2 exist with the store functions every later unit needs.
- **Requirements:** R1, R4, R5, R6, R8, R16, R20, R30.
- **Dependencies:** none.
- **Files:**
  - `migrations/0003_git.sql`
  - `internal/server/store/connections.go`, `repositories.go`, `pipelines.go`, `refs.go`, `events.go`, `runs.go`, with tests `connections_test.go`, `pipelines_test.go`, `refs_test.go`, `events_test.go`, `runs_test.go`
  - `internal/server/store/dispatches.go` (`run_id` on create, a lookup by job token hash)
  - `internal/server/store/audit.go`, `audit_test.go`, `migrate_test.go`
- **Approach:**
  1. Write the migration in the 0002 style: identity ids, `timestamptz` defaults, comments on each table, `lower(name)` unique per project, a partial index on unprocessed `trigger_events`, unique `trigger_events.dedup_key`, unique `runs (trigger_event_id, pipeline_id, source_branch)`, unique `pipelines.status_key`, and the `dispatches` changes.
  2. Store connections with sealed columns as `bytea`; the store never sees plaintext.
  3. Write the repository upsert by connection and `path_key` (KTD8) and the poll-set sync statement (KTD11).
  4. Write `LockRef`: insert the `repo_refs` row when absent, then `SELECT … FOR UPDATE`.
  5. Write event insert, claim with lease, renew, complete with error, and the attempts counter.
  6. Write run insert with the pipeline row lock and `run_name_counters`, run read, the unfinished-CI-run check, and the newest-succeeded-run lookup.
  7. Add `auth` and `webhookSecret` to `secretKeys`.
- **Patterns to follow:** `store/environments.go` (insert by project name, `only` filter), `store/dispatches.go` (claim, `RETURNING`), `conflict`, `affected`, `one`.
- **Test scenarios:**
  - A connection name is unique per project, ignoring case. Another project can reuse it.
  - Two repositories differing only in path case resolve to one row on `github`, and to two on `generic-git`. Two connections to one host repository get two rows, and so two mirrors.
  - A `repo_refs` row inserted by the lock step has no state and no `updated_at`.
  - A second pipeline with the same `statusName` on the same host repository through another project's connection is a conflict. On `generic-git` it is not.
  - Two concurrent claims of one event: exactly one gets it. A claim after the lease expires gets it again.
  - Two inserts with one `dedup_key`: one row.
  - Two runs for one event, pipeline and branch: the second is a conflict. The same event and pipeline on another branch is not.
  - Run numbers from 20 concurrent creations are 1 to 20 with no gap or repeat.
  - The poll-set sync adds a row for a `poll` connection's repository used by a pipeline, removes it when the mode becomes `webhook`, and keeps `baselined` when the mode moves between `poll` and `both`.
  - The audit redaction test covers `auth` and `webhookSecret`.
- **Verification:** store tests pass against PostgreSQL 16; `migrate_test.go` lists the new tables.

### U3. Git mirror and test git host

- **Goal:** a replica can create, fetch and read a mirror with the connection's credentials, and tests can serve real repositories over HTTPS.
- **Requirements:** R9, R10.
- **Dependencies:** none.
- **Files:**
  - `internal/server/gitprovider/mirror.go`, `internal/server/gitprovider/mirror_test.go`
  - `internal/server/gitprovider/gittest/gittest.go`
- **Approach:**
  1. Build the git command runner per KTD6: environment, timeout, scrubbed stderr.
  2. Implement per KTD7: ensure, fetch (with an optional extra refspec), `HasCommit`, `RevParse`, `ReadFile` (`cat-file`, mapping a missing path to `fs.ErrNotExist`), `LsRemote` (all refs or one ref), `ChangedPaths` (`diff --name-only`), `MergeBase`, `Subject` and `Author` (`log -1`), `Branches`, and `EnsureCommit` (the KTD7 order).
  3. `gittest` creates a bare repository, commits files with a fixed identity and date, pushes branches and tags, and serves the repositories through `http-backend` over TLS. It requires a configured `Authorization` header and records each request.
- **Execution note:** start with the `gittest` server and one fetch test, since every later unit depends on both.
- **Patterns to follow:** `internal/agent/service` command wrappers for exec handling; `t.TempDir()` for every repository.
- **Test scenarios:**
  - Fetch from the TLS test host with a token: the mirror has the branch head. The token is in neither the process arguments (recorded by a wrapper) nor any error text.
  - A wrong token fails with an error that contains no token and no URL user info.
  - `ReadFile` at a SHA returns that revision. A missing path returns an error that `errors.Is(err, fs.ErrNotExist)`.
  - `EnsureCommit` for a SHA on a branch fetched after the mirror was created succeeds. A SHA the host does not have fails with a message naming the repository and the SHA.
  - An annotated tag lists its tag object SHA, and peeling it gives the commit.
  - `ChangedPaths` between two commits lists exactly the changed files.
  - Two concurrent fetches of one repository both succeed.
  - A ref of `--output=<temp file>` and a SHA of `--upload-pack=x` are refused before git runs, and the temp file is not created.
- **Verification:** mirror tests pass inside `golang:1.27` with real git.

### U4. Host kinds: auth, webhooks, pull request lists

- **Goal:** each kind can verify and parse a delivery into normalized changes, build its git auth header and URLs, and list open pull requests with paging and rate limits.
- **Requirements:** R2, R15, R17, R18.
- **Dependencies:** none.
- **Files:**
  - `internal/server/gitprovider/kinds.go` (brand-exempt: kind names, URLs, the clone and API base per kind)
  - `internal/server/gitprovider/github.go`, `gitlab.go`, `msgit.go`, `genericgit.go`, with `kinds_test.go`, `webhook_test.go`, `pulls_test.go`
  - `internal/server/gitprovider/testdata/*.json`
- **Approach:**
  1. Define a `Change`: repository path, kind (`branch`, `tag`, `pr`), name, `before`, `after`, deleted, plus for a pull request: number, head, source, target, draft, fork, closed.
  2. Per kind, verify with the R15 table in constant time and return the delivery id.
  3. Parse push and pull request events per R17. Ignore every other event. Treat each pull request event as a full-state sighting (KTD9). Skip `ms-git-repos` fork pull requests (AS14).
  4. Write the pull request list clients for the three hosts with all pages:
     - `github`: `Link` paging, and `ETag` with `If-None-Match`;
     - `gitlab`: `x-next-page`;
     - `ms-git-repos`: `$top` and `$skip`.
  5. Classify rate limits per `docs/git-hosts.md` section 3.5, including `Retry-After` on a `200`.
- **Patterns to follow:** `crypto/hmac` with `hmac.Equal` and `subtle.ConstantTimeCompare`; table-driven tests with fixture files.
- **Test scenarios:**
  - The GitHub test vector (secret `It's a Secret to Everybody`, body `Hello, World!`) verifies, and one changed byte fails.
  - `gitlab` with the right and a wrong `X-Gitlab-Token`. The delivery id comes from `Idempotency-Key` when present, else `X-Gitlab-Event-UUID`.
  - `ms-git-repos` Basic auth with the secret as password passes; a wrong password fails; the delivery id is the payload `id`.
  - `generic-git` `X-Signature-256: sha256=<hex>` passes. A missing `X-Delivery-Id` gives an empty id.
  - A push fixture per kind gives one branch change with `before` and `after`. A delete gives `deleted`, and a tag push gives a `tag` change.
  - Pull request fixtures map `synchronize`, `ready_for_review`, `converted_to_draft`, `edited` with a base change, `closed` and `reopened` to full-state changes. An `assigned` event gives none.
  - A GitHub fork pull request is flagged `fork`. An `ms-git-repos` one gives no change.
  - The GitHub list follows `Link` across 3 pages. A `304` reports unchanged. A `403` with `x-ratelimit-remaining: 0` reports rate-limited until `x-ratelimit-reset`.
  - The GitLab list stops at an empty `x-next-page`. A `429` with `Retry-After: 30` reports a 30 s wait.
  - The `ms-git-repos` list pages with `$skip`.
  - Auth headers per kind match KTD6.
  - A payload whose `before` or `after` is not 40 hex characters, or whose ref starts with `-`, gives no change.
- **Verification:** kind tests pass; the brand lint passes with host names only in `kinds.go`.

### U5. Recording, webhook endpoint and poller

- **Goal:** webhook deliveries and polls record changes once, under the rules of KTD9, and polls run under leases with per-connection rate limits.
- **Requirements:** R15, R16, R17, R18, R19, R20.
- **Dependencies:** U1, U2, U3, U4.
- **Files:**
  - `internal/server/gitprovider/record.go`, `record_test.go`
  - `internal/server/gitprovider/poller.go`, `poller_test.go`
  - `internal/server/api/hooks.go`, `internal/server/api/hooks_test.go`
- **Approach:**
  1. `Record(tx, repository, change, sighting)` applies KTD9 and returns new, duplicate, stale or ambiguous. New inserts a `ref` event; ambiguous inserts a `check` event.
  2. The webhook handler:
     1. Look up the connection; refuse per KTD17.
     2. Verify header-only kinds, then read the body up to 25 MiB.
     3. Verify the delivery.
     4. In one transaction: insert the delivery id (a duplicate answers `202`), find each repository among this connection's repositories (KTD8), and record each change.
     5. Wake the local workers.
  3. The poller runs `CI_GIT_POLL_WORKERS` loops:
     1. Claim a due repository whose connection is not rate limited.
     2. Read the database time.
     3. Run `ls-remote` and list pull requests.
     4. Record each difference, or write the baseline on the first poll.
     5. Set the next poll with ±10 % jitter, or after the rate limit.
     6. Write `last_result` and `last_error`.

     7. Wake the local queue workers when it recorded a change.

     Each poll runs under a 90 s deadline, inside the 2-minute lease. An idle poller looks for due repositories again after 1 s.
- **Patterns to follow:** `api/agentapi.go` handlers outside the user table; `store.InTx`; the watchdog's injected clock for jitter tests.
- **Test scenarios:**
  - Covers AE3. Webhook `A`→`B`, then a poll sees `B`: one `ref` event.
  - Covers AE3. Webhook `A`→`B` and webhook `B`→`C` arrive in reverse order. `C` is ambiguous, so a `check` is queued. The check, seeing `C` on the host, records `C`. `B` is then ambiguous, and its check sees `C`, the same state. Result: one event, of `C`.
  - A poll that started before a webhook recorded `C`, and that saw `B`, records nothing (KTD9).
  - `B`→`C` arrives first and queues a check. While the check's `ls-remote` runs, `A`→`B` lands and records `B`. The check's dropped reading `C` queues another check, which records `C`. Result: events for `B` and `C`, and `repo_refs` at `C`.
  - A `synchronize` to `C`, then a late `ready_for_review` carrying head `B` with no `before`: the head stays at `C`, because a check is queued and finds `C`.
  - A delivery signed with project A's connection secret that names project B's repository records nothing and answers `202`.
  - A force push `B`→`A` whose `before` equals the stored `B` records `A`.
  - A tag deleted and pushed again at the same SHA: two events.
  - A pull request marked ready with the same head records a new state. A pull request missing from the poll's list is recorded closed, unless a webhook updated it after the poll started.
  - Covers R19. The first poll writes every ref and pull request with no event. The next poll after one push gives one event.
  - A rate-limited poll moves the connection's `rate_limited_until`, and other repositories of that connection are not polled before it.
  - A repeated delivery id within 10 minutes answers `202` and records nothing.
  - A delivery for a `poll` connection, or one without a secret, answers `401`.
  - A body over 25 MiB answers `413`. A `gitlab` delivery with a wrong token is refused without reading its body.
  - A store error answers `503`.
  - Two pollers on one repository: one polls, the other skips it.
- **Verification:** recording and poller tests pass under `-race`.

### U6. Filters, cron and run names

- **Goal:** the pure matching rules exist and are tested on their own.
- **Requirements:** R23, R26, R30.
- **Dependencies:** none.
- **Files:**
  - `internal/server/compiler/match.go`, `match_test.go`
  - `internal/server/cronrunner/cron.go`, `cron_test.go`
  - `internal/server/runs/name.go`, `name_test.go`
- **Approach:**
  1. `MatchRef(trigger, ref)` and `MatchPaths(filter, paths)` per R23.
  2. `Parse(cron)` and `Matches(minute)` per KTD15. The parser returns a positioned error for the diagnostic.
  3. `BuildNumber(format, now, vars, rev)` per R30: `$(Date:…)`, `$(Rev:r)` and `$(Rev:.r)` (and `rr` padding), and `$(Build.*)`. It returns a diagnostic for an unknown token or a second `Rev`. It replaces `"/:<>\|?*@` and a trailing `.` with `_`.
- **Patterns to follow:** table tests in `internal/pipeline/expr`.
- **Test scenarios:**
  - Covers AE4. `include: [release/*]`, `exclude: [release/old-*]`: `release/2026/q4` matches, `release/old-1` does not, and `refs/heads/release/x` matches as well.
  - A missing trigger matches every branch. `none` matches nothing. A tag matches only through `tags.include`.
  - `exclude` alone means include `*`.
  - Paths: `src/*` with exclude `src/docs/*`. The changes `src/docs/a.md` and `src/main.go` match; `src/docs/a.md` alone does not.
  - Cron: `*/15 * * * *` fires at minute 0, 15, 30 and 45. `0 2 * * 1-5` fires Monday to Friday at 02:00. Days 0 and 7 are Sunday. `0 0 1 * 1` fires on the 1st and on every Monday.
  - Cron errors: `61 * * * *`, `* * *` and `*/0 * * * *` are refused with the field's position.
  - Names: `$(Date:yyyyMMdd)$(Rev:.r)` at 2026-10-22 with rev 3 gives `20261022.3`. `$(Build.SourceBranchName)` expands. `$(Foo)` is a diagnostic.
- **Verification:** pure tests pass with no database.

### U7. Resolver, file source and run creation

- **Goal:** any caller can compile a pipeline at a commit with pinned resources and store a numbered run, or a failed run with diagnostics.
- **Requirements:** R7, R11, R12, R28, R29, R30.
- **Dependencies:** U1, U2, U3, U4, U6.
- **Files:**
  - `internal/pipeline/schema/triggers.go`, `decode.go` (repository identity on resource triggers; checker methods)
  - `internal/server/compiler/compiler.go`, `helpers_test.go`, `compiler_test.go` (checker delegation, fake resolver)
  - `internal/server/runs/source.go`, `resolver.go`, `create.go`, with `create_test.go`, `resolver_test.go`
- **Approach:**
  1. Extend `schema.Triggers` and the checker per KTD11 and KTD14. Keep every existing compiler test passing.
  2. `source.go`: a `ytree.FileSource` over the mirrors. It maps an alias to its repository and connection, and ensures the commit first.
  3. `resolver.go`: `Pin`, `PoolExists`, `EnvironmentExists` and the connection check against the pipeline's project, with optional override pins (KTD14).
  4. `create.go`: build the `compiler.Context` predefined variables, then compile. On errors, either return them to a manual caller or store a failed run. On success, apply the ref fix-up, pin pipeline resources, and store the run per KTD13.
- **Patterns to follow:** `compiler/helpers_test.go` fakes; `ytree.DirSource` behaviour for a missing file.
- **Test scenarios:**
  - Covers AE1 (store side). A pipeline on the test host compiled at a branch head stores a run with `sourceSha` = the head and self pinned to it.
  - A repository resource at `refs/tags/v1` pins to the tag's commit. One at a SHA the mirror lacks is fetched first.
  - The resolver's connection check refuses a git connection in `both` mode and one with `reportStatus` on, and accepts a `registry` connection. No embedded task takes a git connection input yet, so the check is tested directly. A missing environment is an error.
  - An override pin records the triggering ref and the new SHA.
  - A failed compile stores a `completed`/`Failed` run with diagnostics and the default build number.
  - A queue-time variable `Build.SourceBranch` does not override the predefined value.
  - Two runs of the same name format get `.1` and `.2`. A different name restarts at `.1`.
  - A pipeline resource with no `version` pins the newest `Succeeded` run on its branch.
- **Verification:** runs and compiler tests pass, including the unchanged M3 suite.

### U8. Trigger queue worker and `Finished`

- **Goal:** any replica turns queued events into runs exactly once, for every kind in KTD10.
- **Requirements:** R8, R20, R21, R22, R24, R25, R26, R27, R28.
- **Dependencies:** U5, U7.
- **Files:**
  - `internal/server/runs/worker.go`, `worker_test.go`
  - `internal/server/runs/finished.go`, `finished_test.go`
- **Approach:**
  1. Run the claim loop (KTD10) with the local wake channel and lease renewal.
  2. For `check`: `ls-remote` the ref (or the pull request ref) and record it as a sighting.
  3. For `refresh`: apply KTD11.
  4. For `ref`:
     1. Fetch the repository.
     2. If the default branch moved, refresh the rules of the pipelines on this repository.
     3. Find the candidates: pipelines on this repository, plus pipelines whose rules hold a repository trigger on it.
     4. Per candidate: check that the file exists, read the triggers, match (KTD12), compute changed paths, apply the batch check, then create the run.
  5. For `schedule`: list the branches, filter them, apply `always` and `batch` through `schedule_state`, then create the runs.
  6. For `run_finished`: release a pending batch and start pipeline-resource triggers (KTD12, AS15).
  7. `Finished(ctx, tx, runID)` inserts the `run_finished` event. M7 will call it in the transaction that finishes the run. Tests call it directly.
- **Patterns to follow:** the watchdog `Options` with short timers; `dispatcher.Hub` for the wake channel shape.
- **Test scenarios:**
  - Covers AE1 (queue side). A `ref` event for a push to `main` on a pipeline with no `trigger` creates one `IndividualCI` run.
  - Covers AE8. A push that makes `pipeline.yml` invalid YAML creates a completed `Failed` run with the parse diagnostic.
  - A push on a commit with no pipeline file creates no run (R27).
  - A pull request change matching `pr` creates a `PullRequest` run of the head. Its variables carry the number, source, target and `IsFork`, and its source branch is `refs/pull/<n>/head`.
  - With `drafts: false`, a draft pull request creates no run, and marking it ready creates one.
  - A repository-resource trigger on another repository creates a `ResourceTrigger` run: self pinned to its default-branch head, the resource pinned to the new SHA.
  - With `batch: true` and an unfinished CI run, a push creates no run. `Finished` on that run creates one `BatchedCI` run of the branch's newest SHA. `Finished` with no newer push creates none.
  - A batched push whose worker holds the `pipelines` lock while the run finishes and its `run_finished` is processed: exactly one run of the newest SHA results.
  - One schedule event whose branch filter selects `main` and `release/a` creates two runs. A retry of the event creates none.
  - A refresh at the older SHA that finishes after the refresh at the newer SHA does not overwrite the newer rules.
  - The first pipeline on a repository with no `repo_refs` rows loads its schedules from the mirror's default-branch head.
  - `Finished` on a `Succeeded` run creates a `ResourceTrigger` run of a pipeline whose pipeline resource names it. A `Failed` run creates none, and neither does a trigger with `tags`.
  - Two workers on one event create one run per pipeline. A worker killed after creating one of two pipelines' runs leaves the other to the next worker, with no duplicate.
  - One pipeline whose compile cannot pin a resource gets a failed run. The other pipeline on the same event gets its normal run.
  - An event whose repository cannot be fetched is retried. After 10 attempts each candidate gets a failed run that names the error.
  - Covers AE7. A schedule event with `always: false` on a branch whose head equals the last scheduled run's SHA creates no run.
  - A default-branch push that adds a schedule refreshes the rules. Deleting the file clears them.
- **Verification:** worker tests pass under `-race`.

### U9. Cron runner on the leader

- **Goal:** the leader queues each schedule firing exactly once per minute.
- **Requirements:** R26.
- **Dependencies:** U2, U6.
- **Files:** `internal/server/cronrunner/runner.go`, `runner_test.go`.
- **Approach:** a loop that ticks every 15 s, reads the minute from the database, and evaluates every minute since its last pass within this term (on the first pass, only the current minute). Matching schedules from `pipeline_rules` become `schedule` events with `dedup_key` (KTD15).
- **Patterns to follow:** `watchdog.Run` and its injected clock.
- **Test scenarios:**
  - A schedule `0 2 * * *` gives one event at 02:00 and none at 02:01.
  - Two runners evaluating the same minute (a leader change) give one event.
  - A runner that starts at 02:05 does not queue 02:00.
  - A gap of 3 minutes inside one term queues each missed matching minute.
  - An invalid cron in one schedule does not stop another schedule of the same pipeline.
- **Verification:** runner tests pass with the injected clock.

### U10. REST routes

- **Goal:** admins manage connections and pipelines, developers queue runs, readers read runs, per `docs/api/rest.md` and KTD17.
- **Requirements:** R1, R2, R3, R4, R5, R6, R7, R29, R31.
- **Dependencies:** U1, U2, U7.
- **Files:**
  - `internal/server/api/connections.go`, `pipelines.go`, `runs.go`, with tests `connections_test.go`, `pipelines_test.go`, `runs_test.go`
  - `internal/server/api/server.go` (rows, `Options` fields), `errors.go` (`unprocessable` with diagnostics, `badGateway`), `matrix_test.go`
- **Approach:**
  1. Add the connection routes: R2 auth shapes, defaults and limits from `docs/api/rest.md`, sealing through `Options`, `webhookUrl` from `CI_PUBLIC_URL`, the `pollState` summary (AS8), and the `409` in-use check (AS6). Then sync the poll set.
  2. Add the pipeline routes: the connection must be a git kind of the project; `ls-remote` the default branch (AS3); store the pipeline and queue a `refresh`.
  3. Add the manual queue (AS4, AS5) and `GET /api/runs/{id}`, checked through the run's project.
  4. Add a matrix row for every new route.
- **Patterns to follow:** `api/environments.go` (`project` scope, `inProject`), `api/regtokens.go` (audit inside the transaction).
- **Test scenarios:**
  - Covers R2. `github` with `username` is `400`. `generic-git` with no auth is accepted. `registry` without `password` is `400`.
  - The response never contains `auth` or `webhookSecret`. The audit row holds `***` for both.
  - `pollIntervalSeconds: 29` is `400`. `reportStatus: true` on `generic-git` is `400`.
  - `PATCH` without `auth` keeps it (a following fetch still authenticates). `webhookSecret: null` clears it.
  - `PATCH {url}` without `auth` is `400`, and the stored URL and token are unchanged.
  - Deleting a connection a pipeline uses is `409`.
  - Registering a pipeline on a missing repository or branch is `422`. A pipeline with a broken file is `201`, and its rule error shows after the refresh.
  - A duplicate `statusName` on the same host repository is `409`.
  - Covers AE6. Queueing with `maxParallel: 50%` against `values: [1, 25%]` is `422` with a diagnostic, and no run exists.
  - Queueing `main` gives `201` with `reason: Manual`, `sourceBranch: refs/heads/main`, and an audit `run.queue`.
  - An unreachable host while queueing is `502`.
  - `GET /api/runs/{id}` for a run in a project the caller cannot read is `404`.
  - The matrix covers every new route.
- **Verification:** API and matrix tests pass.

### U11. Git proxy

- **Goal:** an agent with a running dispatch can fetch exactly its run's pinned commits, and nothing else leaves the server.
- **Requirements:** R13, R14.
- **Dependencies:** U1, U2, U3, U4.
- **Files:**
  - `internal/server/gitproxy/proxy.go`, `pktline.go`, with `proxy_test.go`, `pktline_test.go`
- **Approach:**
  1. Write the pkt-line reader and writer, accepting `0000`, `0001` and `0002`.
  2. Check auth and the route per KTD16. Map the alias to the repository and pinned SHAs from the run's resources.
  3. Read the body, check it, and rewrite it (dropping `include-tag`).
  4. Ensure every wanted commit is in the mirror (U3).
  5. Call the CGI handler per KTD16.
- **Execution note:** write the refusal tests first, with hand-built request bodies, before wiring the CGI.
- **Patterns to follow:** `api/agentapi.go` for the job-token refusal code `job_token_invalid`.
- **Test scenarios:**
  - Covers AE5. `git -c http.extraHeader=… fetch --no-tags --depth=1 <proxy>/self.git <A>` succeeds, and the checkout holds the pinned tree.
  - Covers AE5. Fetching another commit `B`, which is in the mirror, is refused. The token of another dispatch is `401`. After the dispatch finishes the token is `401`.
  - A plain `git fetch` (sends `include-tag`) still succeeds, and no tag object reaches the client.
  - Hand-built bodies are refused:
    - `shallow <X>` with `deepen 2147483647`;
    - `deepen-relative`;
    - `deepen 0x7fffffff`;
    - `filter blob:none`;
    - `want-ref refs/heads/main`;
    - `command=object-info`;
    - an uppercase-hex `want`.
  - A gzip-encoded body over 1 KiB is accepted. A body that inflates past 10 MiB is refused.
  - A request without `Git-Protocol: version=2` is `400`. `GET /HEAD`, `GET objects/info/packs` and `POST git-receive-pack` are refused.
  - `ls-refs` answers exactly `0000`.
  - A dispatch with no run is `401`. An alias the run did not pin is `404`.
  - A pinned commit that the host no longer has is `404` with the repository and SHA in the message.
- **Verification:** proxy tests pass with the real `git` client.

### U12. Server wiring and housekeeping

- **Goal:** `serve` runs every M6 piece on every replica, and cron on the leader.
- **Requirements:** R16, R18, R26, R32.
- **Dependencies:** U1-U11.
- **Files:**
  - `internal/server/cli/serve.go`, `serve_test.go`
  - `internal/server/api/server.go` (`Options`: public URL, sealer, mirrors, runs creator, wake channel)
  - `internal/server/store/sessions.go` or a new `housekeeping.go` (pruning)
- **Approach:**
  1. Build the sealer and the mirrors, then the poller, the queue workers and the proxy.
  2. Register `/api/hooks/` and `/api/agent/v1/git/` outside the route tables.
  3. Run the watchdog and the cron runner side by side inside the leader's `fn`.
  4. Housekeeping also prunes `webhook_deliveries` older than 10 minutes, and processed `trigger_events` older than 30 days.
- **Patterns to follow:** the M5 `wg.Go` loops and `stopLoops`.
- **Test scenarios:**
  - `serve` without `CI_MASTER_KEY` exits with the configuration error.
  - `serve` starts, and `POST /api/hooks/999` answers `401` without the `X-Requested-With` header.
  - Shutdown ends the poller, the workers and the cron loop within the 10 s timeout.
- **Verification:** serve tests pass.

### U13. Roadmap acceptance tests

- **Goal:** the M6 roadmap acceptance runs in `make test`.
- **Requirements:** Success Criteria; AE1, AE2, AE3.
- **Dependencies:** U12.
- **Files:** `internal/server/cli/git_e2e_test.go`.
- **Approach:**
  1. Start `serve` in-process with a `gittest` host trusted through a test CA option.
  2. Create a `generic-git` connection, then a pipeline.
  3. Push through a `post-receive` hook that posts a signed delivery to `/api/hooks/{id}`.
  4. Repeat with a `poll` connection at a 30 s interval.
  5. Repeat with `both` mode and a duplicate sighting.
- **Test scenarios:**
  - Covers AE1. A push creates one queued `IndividualCI` run whose `sourceSha` and pinned self SHA equal the pushed commit.
  - Covers AE2. In `poll` mode, the first poll starts no run. A later push creates a run within 35 s.
  - Covers AE3. In `both` mode, a webhook and a poll of the same push give exactly one run.
- **Verification:** the tests pass under `CI_REQUIRE_DB=1`; they skip under `-short`.

### U14. Documentation

- **Goal:** the docs describe what M6 built.
- **Requirements:** all.
- **Dependencies:** U1-U13.
- **Files:**
  - `docs/git-hosts.md`: section 4 step 2, the new sequences, the baseline note in section 3.3, the poll-set and PR-ref TBDs, and section 7.1 on what a pipeline file can reach through its connection.
  - `docs/api/rest.md`: connections CRUD, pipelines, queue, runs, webhooks, the errors table (422 shape, 502), and the open items M6 closes.
  - `docs/api/agent-protocol.md`: the proxy route and its refusals.
  - `docs/security.md`: the webhook table TBDs, the proxy and job-token rows, and fork pull requests.
  - `docs/configuration.md`: the four settings and the M6 sentence.
  - `docs/yaml-reference.md`: name format, filter rules, cron semantics, the schedule's source file, and the pipeline-trigger result.
  - `docs/variables.md`: `Build.SourceBranch` of pull request runs, `Build.RequestedFor`, `Build.Repository.Provider`.
  - `docs/rbac.md`: the redaction keys and the M6 audit sentence.
  - `docs/architecture.md`: component rows and the leader's cron.
  - `docs/tech-debt.md`: TD-08 and TD-36 resolved, TD-41 added.
  - `docs/roadmap.md`: the M7 and M9 hand-off items (System-Wide Impact).
  - `docs/adr/0014-git-mirrors-proxy-and-trigger-queue.md`: the check-based late rule, the 1 s queue poll instead of `LISTEN`, the schedule dedup key and the proxy argument list; marked implemented.
  - `docs/adr/0002-git-creds-job-token-proxy.md`: no partial-clone `filter`.
  - `README.md` where it states what works.
- **Test expectation:** none: documentation only. The brand lint and the `docs/rbac.md` matrix test still run over it.
- **Verification:** every TBD that M6 settles is gone, and the docs match the code.

---

## Verification Contract

Every command runs through `scripts/dev.sh` in Git Bash with `MSYS_NO_PATHCONV=1`, with the `pipelines-testdb` container running.

| Gate | Command | Pass |
|---|---|---|
| Format | `scripts/dev.sh sh -c 'gofmt -l .'` | no output |
| Modules | `scripts/dev.sh go mod tidy -diff` | no diff; no new module |
| Tests | `scripts/dev.sh make test` with `CI_REQUIRE_DB=1` | passes, including the M5 and M6 acceptance tests |
| Race | `scripts/dev.sh go test -race ./internal/server/gitprovider/... ./internal/server/gitproxy/... ./internal/server/runs/... ./internal/server/cronrunner/... ./internal/server/store/... ./internal/server/api/...` | passes |
| Lint and cross | `scripts/dev.sh make lint cross` | vet, staticcheck, licence, brand and SPDX pass |
| Windows vet | `scripts/dev.sh sh -c 'GOOS=windows go vet ./...'` | passes |
| Image | `docker build -f deploy/server.Dockerfile .` | builds; the image runs `git --version` and has `/var/lib/ci/git` owned by 65532 |

## Definition of Done

- Every unit's verification holds, and every gate above passes in one run.
- Each shortcut in code carries a `shortcut: <limit>, <when to upgrade> (TD-nn)` comment with a matching `docs/tech-debt.md` row. TD-08 and TD-36 are resolved.
- No third-party CI product name appears outside `docs/migration/` and `internal/server/gitprovider/kinds.go`.
- No code from abandoned approaches is left in the diff.
- The docs in U14 match the code. ADR 0014 is marked implemented.
- Nothing is committed (user direction until M15).
