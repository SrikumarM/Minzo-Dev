---
title: Scheduler, Deployments and Git Status Reporting - Plan
type: feat
date: 2026-10-22
topic: scheduler-and-deployments
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Scheduler, Deployments and Git Status Reporting - Plan

## Goal Capsule

- **Objective:** A queued run is carried to a final result. Its stages and jobs start in dependency order, deployments roll out batch by batch and stop at the first failed batch, and the git host shows the run's state on the commit and pull request under a stable check name, so teams can require that check before a merge.
- **Means:** Roadmap milestone M7 (`docs/roadmap.md`, M7, items 1 to 14 and its Accept-when). It adds the leader-only scheduler (ADR 0006), the deployment engine (`docs/deployment-strategies.md`), the server-job engine, the cancel cascade, the fork policy, and the git status outbox (ADR 0009, `docs/git-hosts.md` sections 5 and 6). The scheduler TBDs these need are settled here.
- **Product authority:** This plan covers roadmap milestone M7 only. Environment checks, approvals and locks (M10), the step executor on the agent (M8), artifacts and redeploy (M9), secrets and variable groups (M11), the Tier 1 task catalogue (M12) and the web UI (M14) are later milestones and not active scope.
- **Execution profile:** Build and test only inside the `golang:1.27` image through `scripts/dev.sh`, with the `pipelines-testdb` PostgreSQL container. No commit until M15 or until the user asks.
- **Stop conditions:** Stop and report if a decision below proves unworkable against the M1 to M6 code, or if a scheduler step cannot be made idempotent across a leader change.
- **Open blockers:** None.

---

## Product Contract

### Summary

The leader replica walks every active run's stage and job graph from database state, evaluates conditions on the server, and turns ready jobs into dispatches for agents or runs them in the server. Deployment jobs select their targets, roll out in batches, run their lifecycle and outcome hooks, and stop at the first failed batch. Each run state change updates one computed status per commit, which every replica delivers to the git host through an outbox with retries.

### Problem Frame

After M6, a push, pull request, schedule or click creates a run with a compiled plan and pinned commits. The run then stays `queued` forever. No component reads the plan, no dispatch is created outside tests, and agents that poll get nothing. A dispatch an agent completes changes nothing else: its result does not start the next job, and its outputs are dropped.

Deployments are the platform's main purpose. Their rules are designed in `docs/deployment-strategies.md`: target selection, percentage batch sizing, the halt rule, outcome hooks and lost agents. None of that code exists. Several of its open items block it.

Teams want the platform to be the required check on a pull request. Nothing reports a run's state to GitHub, GitLab or `ms-git-repos`. A failed or pending run is invisible on the pull request, so it cannot block a merge.

M5 and M6 also left hand-offs that only a scheduler can close. A fork's pull request run waits with no dispatch policy. A pinned dispatch can be claimed by an agent whose new token no longer covers the environment. The watchdog fails a pinned `on.failure` dispatch after 5 minutes, while the design lets it wait for its agent. The `run_finished` event that starts downstream runs is never queued, and a pipeline trigger with a `stages` filter never fires.

### Key Decisions

- **One reconcile loop on the leader, driven by database state.** Each pass reads a run's state and plan, decides the next actions, and writes them in one transaction. A pass repeated by a new leader finds the work done and does nothing. Event-driven handlers per transition were rejected because a lost or repeated event would skip or double a step. Per-replica scheduling with run row locks was rejected by ADR 0006. Governs R1, R2, R40.
- **Every stage, job and dispatch is visible as a row while it waits.** Stages and jobs exist from the run's start with status `pending`. Skipped later batches exist as `skipped` dispatch rows. The timeline then needs no plan replay. Governs R1, R16, R35.
- **The stage gate is a seam for M10.** A ready stage passes through a check step before its jobs start. In M7 the check step always passes, because no environment has checks yet. M10 adds the checks, approvals and the exclusive lock there. `lockBehavior` is carried in the plan and takes effect with the `exclusive_lock` check in M10. Governs R2.
- **Outcome hooks always run as separate dispatches on the lifecycle agent.** This holds for deployments with and without resources. One placement rule serves the halt rule, the lost-agent rule and the timeline. Governs R13, R17.
- **A job's result is the worst of its dispatches.** A failed `on.success` hook fails the job. Skipped rows do not count. Governs R19.
- **Only `Wait@1` runs in the server in M7.** `ManualApproval@1` needs the approvals inbox and its response API, so it moves to M10. `HttpRequest@1` in `pool: server` moves to M12 with its agent form and its connection inputs. Until then a server job reaching either task fails with a message that names the milestone. Governs R11.
- **A run from a fork waits for a person.** A user with `runs.queue` in the project must authorize it before any job of it reaches an agent. Fork code on a self-hosted agent can reach the internal network, so running it unreviewed is not the default. Governs R26, R27.
- **Fork code reaches no environment before M10.** An authorized fork run builds and tests, but its deployment jobs fail until environment checks exist. Governs R47.
- **Pull request runs never feed other pipelines.** A downstream pipeline pinned to a pull request run would build on unmerged code, and from M9 on fork-built artifacts. Governs R52.
- **A waiting manual stage holds its run open.** The run has no way to end and restart later until stage re-runs exist. A stage condition such as `ne(variables['Build.Reason'], 'PullRequest')` keeps a manual stage out of pull request runs. Governs R43.
- **Closing a pull request ends its runs.** With `pr.autoCancel` on, a new push to the pull request, a close and a merge each cancel the pipeline's unfinished runs of that pull request. The result of such a run can no longer gate anything. Governs R29.
- **The status reporter follows the design as written.** Check names, descriptions, ownership, host states, outbox delivery and retries come from `docs/git-hosts.md` sections 5 and 6 and ADR 0009. This plan records only the deltas. Governs R30 to R37.

### Actors

- A1. **Developer or Release Manager:** queues, cancels and starts manual stages of runs (`runs.queue`, `runs.cancel`), and authorizes fork runs (`runs.queue`).
- A2. **Scheduler:** the leader replica's reconcile loop. It starts stages and jobs, creates dispatches, runs server jobs, applies the halt rule and sets results.
- A3. **Agent:** claims dispatches, runs them (M8) and reports `complete` with a result, outputs and issues.
- A4. **Watchdog:** the leader's 15 s pass that marks agents offline, fails lost dispatches and enforces timeouts.
- A5. **Status worker:** runs on every replica and posts due outbox rows to the git host.
- A6. **Git host:** receives commit and pull request statuses, and sends pull request pushes and closes (M6).

---

### Requirements

**Run, stage and job graph**

- R1. The scheduler starts every queued run that is not waiting for fork authorization. The run becomes `running`, its stages and jobs appear as `pending`, and the run ends `completed` with exactly one result.
- R2. A stage starts when all its dependencies are final, its condition is true, and, for `trigger: manual`, a user has started it. Starting a stage passes through the check step (Key Decisions) and then starts its ready jobs.
- R3. A user with `runs.queue` can start a waiting manual stage of a running run. Starting a stage that is not waiting, or a stage of a run with a cancel request, is a `409 conflict`.
- R43. A run whose only unfinished work is a waiting manual stage, and the stages that depend on it, stays `running` with a pending status until a user starts the stage or cancels the run. A manual stage whose condition is false is skipped without waiting.
- R4. Stage and job conditions are evaluated on the server with the expression engine and the default and skip rules of `docs/expressions.md` (Conditions). A condition sees only direct dependencies: `dependencies.<name>.result`, `dependencies.<name>.outputs[...]` and, in job conditions and variables, `stageDependencies.<stage>.<job>.outputs[...]`. Named status functions accept direct dependencies only.
- R5. Inside a stage, jobs follow their `dependsOn` graph. A job with `continueOnError: true` that fails reports `SucceededWithIssues`.
- R6. A stage's result is the worst result of its jobs, and a run's result is the worst result of its stages. Order from worst: `Canceled`, `Failed`, `SucceededWithIssues`, `Succeeded`. Skipped jobs and stages do not lower a result, and a run whose stages were all skipped is `Succeeded`.
- R7. Runtime `$[ ]` variables are evaluated on the server when their job starts, with the job's dependency contexts. `counter(prefix, seed)` keeps one counter per pipeline and prefix, and grows by one per run: every job and matrix leg of a run reads the same value.
- R8. A job receives its variables merged by the precedence of `docs/variables.md`, with matrix leg variables ranked above job variables. A queue-time variable whose name matches a predefined variable, in any letter case, never replaces the predefined value.
- R9. A job receives the run-time predefined variables: `System.JobId`, `System.JobAttempt` (1), `System.JobName`, `System.StageName`, `System.StageAttempt` (1), `System.PlanId` (the run id), and `System.JobPositionInPhase` and `System.TotalJobsInPhase` for matrix legs and parallel slots.

**Matrix and parallel**

- R10. A matrix job runs one copy per leg and a parallel job one copy per slot, with at most `maxParallel` copies running at once. A failed copy fails only itself; the other copies run on. The job's result is the worst result of its copies. A leg's outputs are read as `<leg>.<step>.<variable>`.

**Server jobs**

- R11. A `pool: server` job runs in the server and never reaches an agent. `Wait@1` waits `delayForMinutes` and then succeeds. The job's `timeoutInMinutes` and a run cancel both end the wait. Any other task in a server job fails the job with a message naming the milestone that adds it.

**Deployments**

- R12. A deployment without VM resources runs one lifecycle dispatch on an agent of its pool. That dispatch runs `preDeploy`, `deploy`, `routeTraffic` and `postRouteTraffic` in order. `rolling` with no resource selector at all (no `resourceType`, `resourceName`, `resourceId` or `tags`) runs the same way, and the compiler warns that it does. R44 decides every other case.
- R13. Outcome hooks run as separate dispatches pinned to the agent that ran the lifecycle dispatch: `on.failure` after a failed lifecycle dispatch, `on.success` after a successful one.
- R14. A VM deployment computes its targets once, when the job starts: the environment's resources that carry all of its `tags`, narrowed to `resourceName` or `resourceId` when given, sorted by name. Resources whose agent is disabled are left out, and the job gets a warning that names them.
- R15. A VM deployment with no targets fails before any dispatch is created, with a message that names the environment and the tags. An offline enabled target fails the job the same way, as `docs/deployment-strategies.md` section 2 states.
- R16. A VM deployment sizes and runs its batches by `docs/deployment-strategies.md` sections 3 and 4, and stops by the halt rule of section 6. Skipped later batches appear as `skipped` dispatches.
- R17. A lost lifecycle dispatch (`AgentLost`) counts as a failed target. Outcome hook dispatches wait for their agent for one job timeout after the hook is queued, instead of the watchdog's 5-minute pinned-offline rule. When that wait ends an `on.failure` dispatch becomes `skipped` with an issue, and an `on.success` dispatch fails with `AgentLost`.
- R18. A pinned deployment dispatch can be claimed only while its agent is still that environment's resource. A queued dispatch whose target resource was removed, or whose agent re-registered without that environment, fails with an issue that says so.
- R19. A deployment job's result is the worst result of its dispatches, outcome hooks included, ignoring `skipped` rows.
- R20. A hook-level `pool` is a compile error, because every hook of a target runs on that target's agent.
- R44. A deployment with `pool: server` is a compile error. A deployment whose environment names a `resourceName`, a `resourceId` or `tags` without `resourceType` is a VM deployment.
- R45. Step names are unique across all hooks of one deployment, so each output key names one step; a repeated name is a compile error.
- R46. A queued lifecycle dispatch whose target agent is disabled fails with the issue code `AgentDisabled`. It counts as a failed target.
- R47. A deployment job of a fork run fails before any dispatch, with a message that environment checks are needed first, until M10 adds them. A plain job of a fork run fails the same way when its resolved pool contains an agent that is a resource of any environment.
- R21. Each step in a deployment dispatch's job message names its hook. `Strategy.CycleName` follows the hook: `PreIteration` for `preDeploy`, `Iteration` for `deploy`, `routeTraffic` and `postRouteTraffic`, and `PostIteration` for `on.failure` and `on.success`.

**Outputs**

- R22. The outputs an agent reports in `complete` are stored with the dispatch and become dependency outputs. The keys follow `docs/expressions.md` (Deployment output variables): `<step>.<variable>` for a job, `<leg>.<step>.<variable>` for a matrix leg, and `<hook>_<resource>.<step>.<variable>` for a VM deployment.
- R48. `complete` never refuses a result because of its outputs. Outputs above the size limit are dropped and the dispatch gets a warning issue.

**Cancel**

- R23. Canceling a run skips every stage, job and dispatch that has not started, unless its condition contains `always()` or `canceled()`. Running dispatches get the cancel request through the heartbeat, and running server jobs end at once.
- R24. A canceled run completes with result `Canceled` once all its work is final, and a dispatch still running after its cancel grace is failed by the watchdog with `TimedOut`.
- R25. Canceling a run that is already completed is a `409 conflict`. Canceling a run that already has a cancel request answers `202` and changes nothing.
- R49. After a cancel, no new outcome hook dispatch is created, and a queued dispatch of a job instance whose condition still holds under `canceled()` stays queued.
- R50. A dispatch that passed its timeout counts as `Failed` with a `TimedOut` issue, even when its agent reports `Canceled`, unless its run has a cancel request.
- R51. A claimed dispatch that never started is canceled, not requeued, when its run has a cancel request.

**Forks and placement**

- R26. A pull request run from a fork waits in `queued`, marked as waiting for authorization, until a user with `runs.queue` in its project authorizes it. The authorization is written to the audit log.
- R27. A job of a fork run receives no secrets, secure files or service connections, and its run pins no repository resource.
- R28. When the scheduler builds a job, it fails the job if a step input names a git connection that now polls or reports status.
- R29. With `pr.autoCancel` on (the default), a new pull request run, a pull request close and a merge cancel the pipeline's unfinished earlier runs of that pull request.

**Status reporting**

- R30. Every run on a `github`, `gitlab` or `ms-git-repos` connection with `reportStatus` on reports its state by `docs/git-hosts.md` sections 5.1 and 5.2: check name, target commit, link, fixed description and the event table.
- R31. A run that failed to compile reports `Compile failed`. A pull request whose path filters exclude it gets the neutral pass, and no run is created.
- R32. One status is computed per pipeline, commit and target, by the ownership rules of `docs/git-hosts.md` section 5.3.
- R33. Statuses are delivered through the outbox of `docs/git-hosts.md` section 5.4, with its coalescing, its lease and its retry table, and each host gets the states and calls of section 6.
- R34. A delivery that stops shows on the run's `gitStatus` entries and on the connection's `statusState`.
- R35. `GET /api/runs/{id}` returns `gitStatus`. `statusState` on a connection gives the number of stopped deliveries and the newest error with its time.
- R36. A replaced connection token makes the connection's stopped rows due again. Switching `reportStatus` off drops the connection's undelivered rows, by `docs/git-hosts.md` section 5.5.
- R37. Status descriptions for approvals, locks and expired approvals are defined and are posted once M10 creates those states.

**Hand-offs and API**

- R38. The transaction that gives a run its final status also queues its `run_finished` event.
- R39. A pipeline trigger with a `stages` filter fires when the upstream run finishes and every listed stage ended `Succeeded` or `SucceededWithIssues`, whatever the run's own result. A trigger with a `tags` filter still never fires.
- R52. A pull request run never fires a pipeline trigger.
- R53. A `pool: server` job's `timeoutInMinutes` may be up to 43200 (30 days), and `0` means 43200. Any other job's `timeoutInMinutes` above 360, and any `cancelTimeoutInMinutes` above 60, is a compile error.
- R40. A new leader continues every active run from the database, and no stage, job or dispatch is started twice.
- R41. `GET /api/runs/{id}/timeline` returns the run's stages, jobs and dispatches with their status, result, wait reason, hook, batch number, target resource and agent. Step records arrive with the executor (M8).
- R42. The status values of runs, stages, jobs and dispatches are fixed and documented in `docs/api/rest.md`.

---

### Key Flows

- F1. Run from queue to result
  - **Trigger:** A run is created `queued` (M6), or a fork run is authorized.
  - **Actors:** A2, A3
  - **Steps:** The scheduler marks the run `running` and the first job start posts `Running`. Ready stages pass the check step and start their ready jobs. Each job becomes dispatches, or runs in the server. Each `complete` wakes the scheduler, which records outputs, sets the job, stage and run results, and starts what became ready.
  - **Outcome:** The run completes with one result, queues `run_finished`, and its final status reaches the outbox.
  - **Covered by:** R1, R2, R4 to R9, R30, R38
- F2. Rolling deployment with a halt
  - **Trigger:** A VM deployment job becomes ready.
  - **Actors:** A2, A3, A4
  - **Steps:** The scheduler snapshots the targets, fails early on none or an offline target, and creates batch 1. When every dispatch of a batch is final, it either creates the next batch or halts. On a halt it creates one `on.failure` dispatch per failed target and marks later batches `skipped`. After the last batch succeeds, it creates one `on.success` dispatch per target.
  - **Outcome:** The job result is the worst of its dispatches.
  - **Covered by:** R13 to R19
- F3. Cancel
  - **Trigger:** A user cancels a run, or `pr.autoCancel` cancels an older pull request run.
  - **Actors:** A1, A2, A3, A4
  - **Steps:** Not-started work is skipped unless its condition allows it. Queued dispatches end as `Canceled`. Running dispatches get the cancel request; the agent reports `Canceled`, or the watchdog fails them with `TimedOut` after the grace.
  - **Outcome:** The run completes `Canceled` and reports it.
  - **Covered by:** R23 to R25, R29
- F4. Status delivery
  - **Trigger:** A run state change alters the computed status of a commit.
  - **Actors:** A2, A5, A6
  - **Steps:** The change upserts the outbox row with the new state. A status worker leases the row, posts it, and marks it delivered only if no newer state arrived. A retryable failure backs off; another failure stops the row and records the error.
  - **Outcome:** The host shows the newest owned status, or the run and connection show why it could not.
  - **Covered by:** R30 to R36
- F5. Fork authorization
  - **Trigger:** A pull request from a fork creates a run (M6).
  - **Actors:** A1, A2
  - **Steps:** The run waits, marked as waiting for authorization. A user with `runs.queue` authorizes it. The scheduler starts it, and its jobs carry no secrets or connections.
  - **Outcome:** Fork code reaches an agent only after a person allowed it.
  - **Covered by:** R26, R27

```mermaid
flowchart TB
  A[Job ready] --> B[Snapshot targets]
  B --> C{No target, or an enabled target offline?}
  C -->|yes| D[Job Failed, no dispatch]
  C -->|no| E[Create batch k]
  E --> F[Wait until every dispatch of batch k is final]
  F --> G{Any target not Succeeded or SucceededWithIssues?}
  G -->|yes| H[on.failure per failed target; later batches skipped]
  H --> I[Job Failed once on.failure dispatches are final]
  G -->|no| J{More batches?}
  J -->|yes| E
  J -->|no| K[on.success per target]
  K --> L[Job result = worst of its dispatches]
```

---

### Acceptance Examples

- AE1. **Covers R16.** Given 10 targets and `maxParallel: '25%'`, when the deployment runs, then batches hold 3, 3, 3 and 1 targets, in name order.
- AE2. **Covers R16, R19.** Given 10 targets at 25% and one target of batch 2 fails, when batch 2 is final, then that target gets one `on.failure` dispatch, the other two targets of batch 2 get no outcome hook, batches 3 and 4 appear as `skipped`, and the job ends `Failed` after the `on.failure` dispatch is final.
- AE3. **Covers R17.** Given a lifecycle dispatch whose agent goes offline, when the watchdog fails it with `AgentLost`, then an `on.failure` dispatch is queued for that agent. If the agent returns within one job timeout after the hook is queued, the `on.failure` dispatch runs. Otherwise it becomes `skipped` with an issue.
- AE4. **Covers R14, R15.** Given tags `iis,web` match no resource, when the job starts, then it fails with a message naming the environment and the tags, and no dispatch is created.
- AE5. **Covers R13, R19.** Given a deployment without resources whose `on.success` hook fails, when the lifecycle dispatch succeeded, then the `on.success` dispatch runs on the same agent and the job ends `Failed`.
- AE6. **Covers R18.** Given a queued `deploy` dispatch pinned to `web-01` in `production`, when `web-01` re-registers with a token that does not allow `production`, then the dispatch is not offered to it and fails with an issue.
- AE7. **Covers R10.** Given a 4-leg matrix with `maxParallel: 2` where leg 2 fails, then at most two legs run at once, legs 3 and 4 still run, and the job ends `Failed`.
- AE8. **Covers R23, R24.** Given a run with a running job and a later stage with condition `always()`, when the run is canceled, then the running dispatch gets the cancel request, the `always()` stage still runs, and the run completes `Canceled`.
- AE9. **Covers R26, R27.** Given a fork pull request run, when no one authorizes it, then no dispatch exists for it. After a user with `runs.queue` authorizes it, its jobs start without secrets.
- AE10. **Covers R29.** Given a pull request run that is running, when the author pushes again, then the new run is queued and the older run is canceled. When the pull request is closed instead, the older run is canceled and no new run starts.
- AE11. **Covers R30, R33.** Given a pull request run on a `github` connection, when it is queued and later succeeds, then the head commit gets `pending` and then `success` under `ci/<statusName>`.
- AE12. **Covers R33, R34.** Given the host answers `503`, the post is retried with backoff. Given it answers `401`, the row stops, the run's `gitStatus` shows `failed` with the error, and the connection's `statusState` counts it.
- AE13. **Covers R32.** Given a push run fails on a commit and then the pull request run on the same head passes, then the status shows `success` from the pull request run.
- AE14. **Covers R39.** Given a downstream pipeline triggers on the upstream's `stages: [Build]`, when the upstream run finishes with `Build` succeeded and a later stage failed, then the downstream run starts.
- AE15. **Covers R40.** Given two replicas both believe they lead and reconcile one rolling run at the same time, then the run ends with the same dispatches as with one leader, and no batch is created twice.
- AE16. **Covers R50.** Given a job that passes its timeout and whose agent stops and reports `Canceled`, when no one canceled the run, then the job is `Failed` with `TimedOut`, and a later job with `condition: failed()` runs.
- AE17. **Covers R43, R3.** Given a run whose last stage is `trigger: manual`, when every other stage is final, then the run stays `running` and its status `pending`. When a user starts the stage, its jobs run and the run completes. When the run is canceled instead, the stage is skipped and the run completes `Canceled`.
- AE18. **Covers R51.** Given a dispatch claimed but not started when its run is canceled, when the agent's next heartbeat no longer reports it, then the dispatch ends `Canceled` and no agent can claim it again.

---

### Success Criteria

- The roadmap's Accept-when holds: simulation tests with fake agents cover the halt rule, percentage batch sizing, `AgentLost` and outcome hook placement. Against a fake git host, a pull request run posts pending then success on the head under `ci/<statusName>`, a `5xx` is retried, and a `401` stops and shows on the run.
- A dispatch for a newly ready job exists within 3 s of the `complete` that made it ready (p95), using the wake-up plus the 2 s tick of ADR 0006.
- A leader change in the middle of a rolling deployment ends with the same dispatches as a run with no leader change.
- `ce-plan` can enrich this document without inventing scheduler behaviour, deployment rules or status semantics.

---

### Scope Boundaries

**Deferred to later milestones**

- Environment checks, approvals, the exclusive lock and `lockBehavior` enforcement (M10). The descriptions `Waiting for approval`, `Waiting for lock` and `Approval expired` are posted from then on.
- `ManualApproval@1` (M10) and `HttpRequest@1` in `pool: server` (M12).
- Step execution, timeline records, logs and runtime `task.setvariable` on the agent (M8). M7 fills the job message and stores `complete` outputs.
- Secret values, variable groups and service connections in job messages (M11). M7 enforces that fork runs get none.
- Redeploy, artifacts in job messages and `Build.IsRedeploy` (M9).
- Run tags, so pipeline triggers with a `tags` filter still never fire.
- Re-running a stage or a job. `System.JobAttempt` and `System.StageAttempt` stay 1.
- Whether the `ms-git-repos` policy reset covers a pull request status posted without an iteration (TD-31). It needs a live host and stays open.

**Outside this milestone's identity**

- GitHub check runs with annotations (TD-29) and a status for `generic-git` (TD-30).
- Partitioning the scheduler across replicas. ADR 0006 keeps one leader.

---

### Dependencies / Assumptions

- The M5 claim, heartbeat cancel list and watchdog stay the mechanism for agent work. M7 extends them rather than replacing them.
- The M6 runs, trigger queue, pull request records and `runs.Finished` stay as built. M7 adds cancellation where M6 records a newer pull request head or a close.
- The agent still fails every claimed job until M8 (TD-37). Scheduler tests use fake agents that claim and complete dispatches through the agent API.
- A pull request's close or merge is visible to M7 because M6 records it, from webhooks and from polls.

### Sources / Research

- `docs/roadmap.md` (M7), `docs/deployment-strategies.md`, `docs/environments-and-approvals.md` (sections 3 and 4), `docs/git-hosts.md` (sections 5 and 6), `docs/expressions.md` (Conditions, contexts), `docs/variables.md`, `docs/yaml-reference.md`, `docs/api/rest.md` (Runs), `docs/api/agent-protocol.md` (JobMessage, complete, cancel).
- ADR 0006 (leader and claims), ADR 0009 (status outbox), ADR 0011 (plan format), ADR 0013 (claims and liveness), ADR 0014 (trigger queue).
- `internal/pipeline/plan/plan.go`, `internal/server/store/dispatches.go`, `internal/server/watchdog/watchdog.go`, `internal/server/api/agentapi.go`, `internal/server/runs/finished.go`, `migrations/0002_agents.sql`, `migrations/0003_git.sql`.
- Prior plans: `docs/plans/2026-10-21-2248-feat-agent-connectivity-plan.md`, `docs/plans/2026-10-22-0125-feat-git-triggers-and-runs-plan.md` (M7 hand-offs).

---

## Planning Contract

Product Contract preservation: changed R3, R7, R17, R25, R39 and AE15; added R43 to R53, AE16 to AE18 and three Key Decisions. R7 now grows `counter()` once per run, as `docs/expressions.md` already states. R17 fails an expired `on.success` dispatch instead of skipping it. AE15 now describes two reconcilers running at once, which is the real failover case. The other changes close gaps that flow analysis found: a manual stage that never ends (R43), fork code on deployment targets (R47), pull request runs feeding other pipelines (R52), a canceled run's claim being requeued (R51), timeouts reported as cancels (R50), output limits (R45, R48), disabled targets (R46), deployment pool and resource shorthand (R44), and timeout bounds that the database already enforces (R53). The user directed that no questions be asked, so these product calls were settled from the docs and are listed as AS1 to AS12. The deferred planning questions are answered by KTD2, KTD3, KTD15 and KTD19, so that list is removed. Document review then narrowed R12 to `rolling` with no resource selector (so R44 is not contradicted), measured R17's outcome-hook wait from when the hook is queued, made R36 drop undelivered rather than due rows, and extended R47 to plain fork jobs on an environment's agents, which the Key Decision on fork code already required.

### Key Technical Decisions

- KTD1. **Packages follow `docs/architecture.md`, and nothing imports the scheduler.**
  - `internal/server/scheduler` (new): the listener and tick loop, the reconcile transaction, the pure decision step, conditions and contexts, job instances and job messages, the deployment engine.
  - `internal/server/servertasks` (new): `Wait@1` and the messages for server tasks that later milestones add.
  - `internal/server/gitprovider`: status ownership and outbox writes (`statuses.go`), host status calls (`status.go`), the delivery worker (`statusworker.go`). `docs/architecture.md` names `gitprovider` as the status reporter, and it already imports `store`.
  - `internal/server/store`: stage, job instance, counter, outbox and neutral-pass statements, and the run cancel, authorize and finish primitives. The cancel primitive lives here so `runs`, `api` and `scheduler` share it without an import cycle.
  - Import direction: `scheduler` imports `runs`, `gitprovider`, `servertasks`, `store`, `compiler`, `expr` and `plan`. `runs` imports `gitprovider` and `store`. Only `cli` imports `scheduler`.
- KTD2. **One forward migration, `migrations/0004_scheduler.sql`.**
  - `runs` gains `cancel_requested_at`, `canceled_by_user_id`, `authorized_at`, `authorized_by_user_id`, `auto_cancel` (default false), `reconcile_failures` (default 0), `waiting_reason` (NULL, `fork` or `manual`: the run's only unfinished work waits for a person), `status_stale` (default false), a partial index on unfinished runs, and an index on `(pipeline_id, source_sha)` for status ownership.
  - `run_stages`: one row per Plan stage, unique per run and name, with position, status (`pending`, `waiting`, `running`, `completed`), waiting reason, result, the user who started a manual stage, and times.
  - `run_jobs`: one row per job instance, unique per stage, job name and instance (`''`, a leg name or a slot number). It holds position and total in the phase, kind (`job`, `deployment`, `server`), status (`pending`, `running`, `completed`), result, `deadline_at`, issues, a VM target snapshot, `batch_size`, `halted_batch`, `server_state` and times.
  - `dispatches` gains `job_id`, `hook` (`NOT NULL DEFAULT 'job'`, one of `job`, `lifecycle`, `on_failure`, `on_success`), `batch_no`, `environment_resource_id` (`ON DELETE SET NULL`), `target_name`, `outputs` (default `{}`) and `wait_until`. A unique index on `(job_id, hook, target_name) NULLS NOT DISTINCT WHERE job_id IS NOT NULL` stops a repeated create. It is keyed on the immutable target name, so removing a resource or an agent never trips it.
  - `pipeline_counters (pipeline_id, prefix, value)` and `run_counter_values (run_id, prefix, value)` (R7).
  - `git_status_outbox`: one row per connection, repository, commit, status name, target and pull request number (`0` for the commit target), with the owner run, platform state, description, link, GitLab `ref`, `state_version`, `delivered_version`, the last state and description delivered to the host, attempts, `due_at`, `claimed_until`, `first_failed_at`, `stopped_at`, `last_error` and `updated_at`. Foreign keys cascade from connections, repositories and pipelines.
  - `pull_neutral_passes (pipeline_id, pull_number, sha, created_at)`.
  - Triggers send `pg_notify('ci_run', run_id)` when a dispatch's status changes to `finished` and it has a run, when a run is inserted, when `cancel_requested_at` or `authorized_at` is set on a run, and when a stage's starting user is set. Inserting a row that is already `finished` (a skipped batch) sends nothing.
  - `0002` and `0003` are not edited. `migrate_test.go` lists the new tables.
- KTD3. **The reconcile transaction.**
  1. The listener holds one dedicated connection with `LISTEN ci_run`, reconnects with backoff from 1 s to 30 s, and sweeps every unfinished run after a reconnect. It copies the loop shape of `dispatcher/hub.go` rather than changing the M5 hub.
  2. Woken run ids are reconciled one at a time on the leader. A 2 s tick sweeps every unfinished run whose `waiting_reason` is NULL, and every run with `status_stale` set, completed or not (TD-47). A run waiting for a person has no timer; the authorize, stage-start and cancel triggers wake it. The sweep after a reconnect and the sweep when a leader term starts include waiting runs.
  3. One reconcile: begin; read `now()` from the database; lock the run row `FOR UPDATE`; return if it is completed; read its stages, job instances and dispatches, each in one statement after the lock; decode the Plan (cached per run); decide; apply; recompute the git status inside a savepoint; commit.
  4. Guarded writes: queued dispatches are canceled or expired only `WHERE status = 'queued'`; running ones are flagged in a later statement only `WHERE status = 'running' AND cancel_requested_at IS NULL`; the scheduler never finishes a running dispatch.
  5. A failed reconcile increments `reconcile_failures` in its own transaction, except for a canceled context, a deadlock (`40P01`), a serialization failure (`40001`) or a unique violation (`23505`), which the next reconcile resolves. Every reconcile that commits resets a non-zero count to 0, so only 10 consecutive counted failures finish the run `Failed` with "internal scheduler error: …" through the normal finish path: queued dispatches canceled, running ones flagged, `run_finished` queued, status recomputed.
  6. A status recompute error rolls back to the savepoint, is logged and is not counted, because reporting never changes a run. The reconcile then sets `status_stale` on the run in the outer transaction; the tick recomputes such a run and clears the flag when the recompute succeeds.
  7. A queued run without a Plan completes `Failed` with a diagnostic. Dispatches without a run are ignored.
- KTD4. **Status values.**
  - Runs: `queued`, `running`, `completed`. A queued fork run waiting for authorization shows `waitingReason: fork`; a running run held only by waiting manual stages shows `waitingReason: manual`.
  - Stages: `pending`, `waiting` (reason `manual`), `running`, `completed`. Job instances: `pending`, `running`, `completed`.
  - Dispatches keep `queued`, `running` and `finished` in the database. The REST API shows `queued`, `running`, `canceling` (running with a cancel request) and `completed`.
  - Results: `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled`, `Skipped`. Roll-up per R6 and R19.
- KTD5. **Conditions and contexts.**
  - A runtime `expr.Env` per evaluation, with `Names` for `variables`, `dependencies` and `stageDependencies`, and a `StatusProvider` over direct dependencies.
  - `dependencies.<job>` of a matrix or parallel job holds the roll-up result and the outputs of every instance under `<instance>.<step>.<variable>`. A stage condition's `dependencies.<stage>.outputs` keys are `<job>.<key>` with the job's own keys.
  - `canceled()` is true when the run has a cancel request. `succeeded()` is false then, and false when a dependency was `Skipped`.
  - A condition that fails to evaluate fails its stage or instance with an issue that quotes the error.
- KTD6. **Variables and counters.**
  - Merge order (R8): pipeline settings, queue-time, root, stage, job, leg. Group entries are skipped until variable groups exist (M11).
  - Queue-time names equal to a predefined name under `strings.EqualFold` are dropped, the same comparison `runs` uses at creation.
  - The compile-time predefined values are rebuilt from the run row by a function exported from `runs`, so creation and scheduling share one source. The scheduler adds `Build.BuildId`, `Build.BuildNumber`, `System.JobId` (the instance id), `System.JobAttempt` (1), `System.JobName`, `System.StageName`, `System.StageAttempt` (1), `System.PlanId`, `System.JobPositionInPhase`, `System.TotalJobsInPhase`, the `Environment.*` and `Strategy.Name` values.
  - `$[ ]` values are evaluated in declared order. An error fails the instance with an issue.
  - `counter()` reads `run_counter_values` first. The first evaluation in a run increments `pipeline_counters` (starting at the seed) and stores the value for the run, inside the reconcile transaction.
- KTD7. **The job message** fills the JobMessage of `docs/api/agent-protocol.md`.
  - `run`, `job` (`name`, `kind`, `displayName`, `hooks`, `strategy`, `environment`), `variables`, `secrets: {}`, `repositories`, `artifacts: []`, `container: null`, `services: {}`, `connections: {}` and `steps`.
  - Each step has `seq` from 1, `kind`, `hook` on deployments, `task` (`name`, `version`, `handler: native`), `inputs`, `env`, `condition`, `continueOnError`, `timeoutInMinutes`, `retryCountOnTaskFailure` and `displayName`. A checkout step carries `alias` and its options. Disabled steps are left out. `job.cycle` is dropped; the agent derives `Strategy.CycleName` per step (R21).
  - Repository URLs contain the dispatch id, so the dispatch is inserted first and its message completed in the same transaction.
- KTD8. **Timeouts and deadlines.** A dispatch takes the job's `timeoutInMinutes` (`0` gives 360) and `cancelTimeoutInMinutes`. An instance's `deadline_at` is its start plus its timeout, with `0` giving 43200 for a server job (R53). Queue time does not count (TD-48). An outcome hook dispatch's `wait_until` is its creation time on the database clock plus the job's `timeoutInMinutes` (`0` gives 360), so a hook created late in a long rollout still gets a full wait.
- KTD9. **Matrix and parallel throttling.** Ready instances start in position order while fewer than `maxParallel` instances of the job are running (`0` means all). A pool name with `$(…)` is expanded with the instance's variables. An unknown pool fails the instance.
- KTD10. **Server jobs.** `servertasks` exposes one step function: given a task, its inputs, the stored progress and the database time, it returns done, a result, or a time to look again. `Wait@1` accepts whole minutes from 0 to 86400. `ManualApproval@1` fails with "`<task>` runs in pool: server from milestone M10"; `HttpRequest@1` and any other task fail with the same message naming M12, which adds the server task catalogue. Step conditions default to `succeeded()` over the steps so far. Step records go into `server_state` for the timeline.
- KTD11. **The deployment engine.**
  - Resourceless: one `lifecycle` dispatch in the job's pool with its demands. Outcome hooks are pinned to the lifecycle dispatch's agent, in the same pool. A resourceless lifecycle dispatch that no agent claimed has no agent to pin a hook to, so it gets none.
  - VM snapshot: the environment's resources in the run's project, with their agent's pool, enabled and online flags. Tags are split on commas, trimmed and compared ignoring case. `resourceName` (ignoring case) or `resourceId` narrows the set. The list is sorted in Go by byte order of the name, not by database collation. The snapshot is stored on the instance.
  - Each lifecycle dispatch takes the target agent's pool, so the claim and the wake-up reach it. A target whose resource row is gone, or now belongs to another agent, is inserted already finished as `Failed` with `TargetRemoved`, so the halt rule applies instead of a foreign-key error.
  - Rows inserted already finished (`Skipped` later targets, `TargetRemoved` targets) carry `target_name`, `batch_no` and the snapshot's pool only, with `pinned_agent_id` and `environment_resource_id` NULL, so an agent or resource deleted after the snapshot cannot fail the insert. The timeline names their target from `target_name`.
  - Halt: when every lifecycle dispatch of batch `k` is finished and one failed, the instance stores `halted_batch = k`, creates one `on_failure` dispatch per failed target that has an agent (the agent that claimed it, else its pin; a `TargetRemoved` row has neither), and inserts `Skipped` rows for every later target. After the last batch succeeds, one `on_success` dispatch per target.
  - No outcome hook is created after a cancel (R49).
  - Outcome expiry: a queued outcome dispatch past `wait_until` becomes `Skipped` (`on_failure`) or `Failed` with `AgentLost` (`on_success`).
- KTD12. **Claim, heartbeat and watchdog changes to M5 code.**
  - `Claim` and `QueuedCandidates` add `d.target_name IS NULL OR EXISTS (SELECT 1 FROM environment_resources r WHERE r.id = d.environment_resource_id AND r.agent_id = <claiming agent> FOR SHARE)`. The test is on `target_name`, which never changes, not on `environment_resource_id`, which `ON DELETE SET NULL` clears; a targeted dispatch whose resource is gone therefore stays unclaimable until the watchdog fails it.
  - The lost-claim requeue in `store.Heartbeat` requeues only when neither the dispatch nor its run has a cancel request; otherwise the dispatch finishes `Canceled` (R51).
  - Watchdog steps: `FailPinnedToOffline` skips outcome hooks. New steps fail queued targeted lifecycle dispatches whose agent is disabled (`AgentDisabled`, R46), and queued dispatches with `target_name IS NOT NULL` whose resource is gone or moved (`TargetRemoved`), using the same membership test as the claim.
  - `internal/protocol` gains the issue codes `AgentDisabled`, `TargetRemoved` and `OutputsDropped`.
  - The cancel-grace failure message no longer says the job timed out.
- KTD13. **`complete`.** Outputs are a JSON object of strings and carry non-secret output variables only. Secret outputs travel only through `POST /dispatches/{id}/variables` into encrypted `run_variables`, and M7 passes none to downstream jobs (M11). Above 64 KiB they are dropped with an `OutputsDropped` warning (R48). In the same statement, a `Canceled` result past `timeout_at` on a run without a cancel request is stored as `Failed` with a `TimedOut` issue (R50).
- KTD14. **The cancel cascade** (R23, R49).
  - The API sets the run's cancel request only when unset.
  - A queued run with a cancel request completes `Canceled` with every stage `Skipped`.
  - A running run: each stage or instance that has not started is evaluated with `canceled()` true, and becomes `Skipped` when false. A waiting manual stage becomes `Skipped`. Queued dispatches of skipped instances become `Canceled`. Running dispatches are flagged on every pass. Server jobs end `Canceled`.
  - The run completes `Canceled` once every row is final.
  - Manual wait (R43, AS1): when a run's only unfinished work is waiting manual stages and the stages that depend on them, the reconcile sets `waiting_reason = 'manual'` and queues a `run_waiting` trigger event, whose handler runs the M6 batch `release`. Any other state clears `waiting_reason`. `store.HasUnfinishedCIRun` and `store.ScheduleStateOf` treat a `manual` waiting run as finished.
- KTD15. **Status ownership** (`gitprovider.Recompute(tx, pipeline, sha)`).
  - It is called by the scheduler when a run starts, when its first instance starts, and when it completes; by `runs.Create` for queued and compile-failed runs; and by the neutral-pass upsert.
  - Before reading, it takes `pg_advisory_xact_lock` on a hash of connection, repository, commit and status name. Lock order is pipeline row (run creation only), then run rows, then the status lock. `runs.Create` therefore runs auto-cancel before recompute. The scheduler never locks a pipeline row, and `store.LockPipeline` takes `FOR NO KEY UPDATE OF p`, so the foreign-key checks of the scheduler's inserts (counters, outbox rows) never wait on run creation.
  - Pull request results come from the open pull requests whose recorded head in `repo_refs` is the commit: the newest pull request run of the pipeline for that number on the commit, or the neutral pass when it is newer. Worst first: `failed` and `canceled`, then `pending` and `running`, then `succeeded` and `neutral`. A fork pull request whose run was never authorized (still waiting, canceled before authorization, or failed to compile) counts only when no other pull request or run has a result on the commit, so a fork cannot hold back or fail another pull request's check on a shared head. Otherwise the newest run of the pipeline on the commit owns the status.
  - Descriptions use the fixed templates. `Failed: <stage>` names the first failed stage by position.
  - The row is upserted only when the state or description changed: `state_version` goes up, the row is due, `stopped_at`, `attempts` and `first_failed_at` are cleared, `claimed_until` is untouched. `ms-git-repos` also gets one pull request target row per open pull request with a result.
  - A run with an empty commit is never reported. A pull request head change only drops the due pull request target rows of older commits (`docs/git-hosts.md` section 5.4 rule 4); the old commit's status is not recomputed.
- KTD16. **Status delivery.**
  - Two worker loops per replica claim one due row at a time with `SKIP LOCKED`, skipping connections whose `rate_limited_until` is in the future. Each claim takes a 60 s lease and counts an attempt. Posts have a 20 s timeout. Idle workers look again after 1 s, and a recompute on the same replica wakes them.
  - After a `2xx`, `delivered_version` is set only if `state_version` still matches. The lease is cleared either way.
  - Retries follow `docs/git-hosts.md` section 5.4, reusing `rateLimit` in `kinds.go`. A GitHub rate limit also sets the connection's `rate_limited_until`. A network error or a post timeout sets it to the row's next due time, so one unreachable host cannot hold both workers for 20 s per row while other connections wait. Stopping records `stopped_at` and `last_error`.
  - GitLab: a host state equal to the last delivered state and description is skipped, `pending` after `running` is sent as `running`, and a `400` that rejects the state change counts as delivered and is logged (TD-49).
  - Replacing a connection's credentials makes its stopped rows due again. Switching `reportStatus` off deletes its undelivered rows. Housekeeping deletes delivered rows older than 30 days.
- KTD17. **Auto-cancel and close** (R29). A pull request run stores `auto_cancel` from the `pr.autoCancel` of the file that created it, or `true` when that file did not compile. Creating a pull request run locks the older unfinished runs of its pipeline and pull request number, in id order, and requests the cancel of each one whose own `auto_cancel` is true. A close or merge does the same for that number in every pipeline of the repository. Only the older run's flag decides; the new run's flag does not.
- KTD18. **Downstream triggers.** `finished` skips pull request runs (R52). A run with any result is checked against triggers that have a `stages` filter, using its stage results. A trigger without `stages` still needs a `Succeeded` run. `tags` filters still never fire (TD-46 stays).
- KTD19. **REST routes** (each with a route-table row and a matrix-test row).
  - `POST /api/runs/{id}/cancel` (`runs.cancel`): `202` with the run; `409` when completed; audit `run.cancel`.
  - `POST /api/runs/{id}/authorize` (`runs.queue`): `200`; `409` unless it is a waiting fork run without a cancel request; audit `run.authorize`.
  - `POST /api/runs/{id}/stages/{name}/start` (`runs.queue`): `202`; `404` for an unknown stage; `409` per R3; audit `run.stage.start`.
  - `GET /api/runs/{id}/timeline` (`*.read`).
  - `GET /api/runs/{id}` adds `gitStatus`, `waitingReason` and `cancelRequested`. Connection reads add `statusState`.
  - Every mutation locks the run row `FOR UPDATE` before it checks state.
- KTD20. **Serve wiring.** The scheduler runs as one more goroutine of the leader term, with a new instance and its own listener connection per term. The status workers run on every replica outside the leader term and use the `hostClient` seam. The scheduler reads the task catalogue through an accessor on the compiler, so one catalogue is loaded. Serve still stops within 10 s.
- KTD21. **Compile rules** in `internal/pipeline/schema`: R20, R44, R45 and R53 are errors with positions, and `rolling` without VM resources is a warning (R12).
- KTD22. **Test harness.** Scheduler tests run against the test database. They build runs from Plan JSON with `store.CreateRun`, and fake agents claim and complete through `store.Claim` and `store.Complete`. Time moves by updating rows, because the reconcile uses the database clock. Status tests replace the host client with an in-process round tripper that records requests and plays scripted answers per host kind.

### Assumptions

- AS1. A waiting manual stage holds its run `running` (R43). For batched CI and batched schedules such a run counts as finished, so it never holds back the next run of its branch. Recorded as TD-50.
- AS2. Fork runs may build but not deploy, and never run on an environment's agent, until M10 (R47).
- AS3. Pull request runs never fire pipeline triggers (R52).
- AS4. After a cancel, no outcome hook runs, even for targets that failed before it (R49).
- AS5. A timeout reported as `Canceled` is `Failed` (R50).
- AS6. `resourceName`, `resourceId` or `tags` imply `resourceType: virtualMachine` (R44), the same as the shorthand `environment: prod.web-01`.
- AS7. A disabled target fails its queued lifecycle dispatch at once rather than after 5 minutes (R46).
- AS8. A GitLab `400` for an invalid state change counts as delivered (TD-49). Not tested against a live GitLab.
- AS9. Outputs are capped at 64 KiB per dispatch (R48).
- AS10. `Running` is posted when the reconcile starts the run's first job instance, not when an agent claims it, so no status write sits on the claim path.
- AS11. A pipeline trigger's `stages` filter is evaluated when the upstream run finishes, not when the stage finishes (TD-51).
- AS12. Status workers poll every second instead of holding a `LISTEN` connection, like the trigger queue workers.

### High-Level Technical Design

Components and data flow:

```mermaid
flowchart TB
  subgraph Any replica
    AG[agent API: claim, complete, heartbeat] --> D[(dispatches)]
    API[REST: cancel, authorize, start stage] --> R[(runs, run_stages)]
    RW[runs worker: create, auto-cancel, close, neutral pass] --> R
    RW --> SR[gitprovider.Recompute]
    SW[status workers x2] --> O[(git_status_outbox)]
    SW --> H[git host status API]
  end
  subgraph Leader
    L[listener LISTEN ci_run + 2 s tick] --> RC[reconcile run under row lock]
    RC --> J[(run_jobs)]
    RC --> D
    RC --> ST[servertasks]
    RC --> SR
    WD[watchdog] --> D
  end
  D -- trigger: finished --> L
  R -- trigger: insert, cancel, authorize, stage start --> L
  SR --> O
```

Stage and job instance lifecycle:

```mermaid
stateDiagram-v2
  [*] --> pending
  pending --> completed_skipped: condition false, or cancel
  pending --> waiting: trigger manual
  waiting --> running: user starts the stage
  waiting --> completed_skipped: cancel
  pending --> running: dependencies final, condition true
  running --> completed: every instance or dispatch final
  completed_skipped --> [*]
  completed --> [*]
```

Dispatch lifecycle with hooks:

```mermaid
stateDiagram-v2
  [*] --> queued: reconcile creates (job, lifecycle, on_failure, on_success)
  [*] --> finished_skipped: later batch after a halt
  [*] --> finished_failed: target removed at batch creation
  queued --> running: claim (pin and resource membership)
  queued --> finished_canceled: run canceled, condition false
  queued --> finished_failed: lifecycle pinned agent offline 5 min, disabled, or target removed
  queued --> finished_expired: outcome hook past wait_until
  running --> queued: lost claim, no cancel request
  running --> finished_canceled: lost claim of a canceled run
  running --> finished: complete, AgentLost, or TimedOut
```

Status delivery:

```mermaid
sequenceDiagram
  participant W as writer tx (reconcile, create, neutral pass)
  participant O as git_status_outbox
  participant S as status worker
  participant G as git host
  W->>O: status lock, compute owner, upsert if changed (state_version+1, due)
  S->>O: claim due row SKIP LOCKED, lease 60 s, commit
  S->>G: POST status (20 s timeout)
  G-->>S: 2xx / 409, 429, 5xx / other 4xx
  S->>O: delivered_version = v if state_version = v / backoff / stopped
```

### Sequencing

U1 and U3 come first and can run in parallel. U2 and U8 follow U1. U4 follows U1 and U2. U5 follows U3 and U4, and U6 follows U4. U7 follows U2 and U5. U9 follows U8, and U10 follows U1 and U8. U11 follows U1, U4 and U8. U12 wires U4, U9 and U10. U13 and U14 close the milestone.

### System-Wide Impact

- **M5 claim path.** The claim gains one indexed `EXISTS` for targeted dispatches only. Plain dispatches keep their plan.
- **M6 run creation.** Creating a run now also recomputes the status and may cancel older runs, inside the same transaction, taking the status lock of KTD15. `store.LockPipeline` becomes `FOR NO KEY UPDATE`; the two M6 callers keep their behaviour, because run creations still exclude each other.
- **Connection pool.** The scheduler adds one dedicated connection on the leader, and the status workers use the shared pool.
- **Existing tests.** `internal/server/cli/git_e2e_test.go` expects a run to stay `queued`. Once the scheduler runs in serve it accepts `queued` or `running`.

### Risks

| Risk | Mitigation |
|---|---|
| Reconcile cost grows with active runs | Measured in U13. TD-47 records the full sweep; the upgrade is a sweep of runs with a due timer only |
| Deadlock between run creation, the scheduler and status locks | Fixed lock order (KTD15) and a concurrency test in U8 |
| A bug in one run's plan wedges the loop | Per-run count of consecutive failures and the internal-error finish (KTD3) |
| Runs waiting for a person pile up in the sweep | The tick skips runs with `waiting_reason` set (KTD3); U13 measures the tick with several hundred waiting runs |
| GitLab state rules differ from the docs | TD-49, fake GitLab models forward-only states |
| Brand lint trips on status strings | Host names stay in `gitprovider/kinds.go`; tests use kind constants |

### Considered and not built

- A `LISTEN` connection per replica for status workers: a one-second poll is enough for a status (AS12).
- Partitioning the scheduler by project: one leader handles the stated scale (ADR 0006). Revisit when the tick nears 2 s.
- Re-running stages or jobs, and completing a run that still has a manual stage: no product requirement in M7 (TD-50).
- Recomputing an old commit's status when a pull request head moves: nothing on the host reads it any more.

### Research That Shaped These Decisions

- Pattern scan of the M5 and M6 code: unique-index, pool and timeout limits of `dispatches`; the lost-claim requeue in `store.Heartbeat`; the closed pull request path in `runs/worker.go`; the `downstream` gate in `runs/finished.go`; the `hostClient` seam.
- Flow analysis of the plan against the code: the unique-key failure on resource removal, the requeue of a canceled claim, the status write-skew race, counters per job, pull request runs firing triggers, and timeouts reported as cancels.

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Schema and store | `migrations/0004_scheduler.sql`, `internal/server/store/{stages,jobs,outbox,counters}.go`, `runs.go`, `dispatches.go` | none |
| U2 | Claim, heartbeat, complete and watchdog | `internal/server/store/{dispatches,agents}.go`, `internal/server/watchdog/watchdog.go`, `internal/server/api/agentapi.go`, `internal/protocol/protocol.go` | U1 |
| U3 | Compile rules | `internal/pipeline/schema/{decode,validate}.go`, `internal/server/compiler/compiler.go` | none |
| U4 | Scheduler loop and run lifecycle | `internal/server/scheduler/{scheduler,listen,reconcile,decide,results}.go` | U1, U2 |
| U5 | Job instances, conditions, variables and messages | `internal/server/scheduler/{jobs,context,variables,message}.go`, `internal/server/runs/create.go` | U3, U4 |
| U6 | Server jobs | `internal/server/servertasks/*`, `internal/server/scheduler/server.go` | U4 |
| U7 | Deployment engine | `internal/server/scheduler/deploy.go` | U2, U5 |
| U8 | Status ownership and outbox writes | `internal/server/gitprovider/statuses.go`, `internal/server/store/outbox.go` | U1 |
| U9 | Status delivery | `internal/server/gitprovider/{status,statusworker}.go`, `internal/server/api/connections.go` | U8 |
| U10 | Run hand-offs in `runs` | `internal/server/runs/{create,worker,finished}.go` | U1, U8 |
| U11 | REST routes | `internal/server/api/{runs,timeline,server}.go`, `matrix_test.go` | U1, U4, U8 |
| U12 | Server wiring | `internal/server/cli/serve.go`, `git_e2e_test.go` | U4, U9, U10 |
| U13 | Simulation and acceptance tests | `internal/server/scheduler/sim_test.go`, `internal/server/cli/scheduler_e2e_test.go` | U1-U12 |
| U14 | Documentation | `docs/**`, `docs/adr/0015-…` | U1-U13 |

### U1. Schema and store

- **Goal:** the tables, columns, indexes and triggers of KTD2 exist, with the store functions every later unit uses.
- **Requirements:** R1, R7, R22, R26, R29, R32, R33, R40, R41.
- **Dependencies:** none.
- **Files:**
  - `migrations/0004_scheduler.sql`
  - `internal/server/store/stages.go`, `jobs.go`, `counters.go`, `outbox.go`, with tests `stages_test.go`, `jobs_test.go`, `counters_test.go`, `outbox_test.go`
  - `internal/server/store/runs.go`, `dispatches.go`, `pipelines.go`, `events.go`, `runs_test.go`, `dispatches_test.go`, `migrate_test.go`, `sessions.go` (housekeeping)
- **Approach:**
  1. Write the migration in the 0003 style, with a comment above each table and trigger.
  2. Run statements: start (`running`, `started_at`), finish (status, result, `finished_at`, then `runs.Finished` by the caller), request cancel (only when unset, returns whether it changed), authorize, the failure counter, and the active-run list.
  3. Stage and instance statements: create all rows for a run, read all rows of a run, and status, result and progress updates.
  4. Dispatch statements: create with the new columns, read all of a run, cancel queued by id set, flag running of a run, expire outcome hooks, insert finished rows (skipped or failed) with an issue.
  5. Counter statements per KTD6, modelled on `NextRev`.
  6. Outbox statements: upsert per KTD15, claim with lease per KTD16 (modelled on `ClaimEvent`), finish delivered or retry or stop, make due by connection, delete undelivered by connection, rows for a run's `gitStatus`, and the connection's `statusState` aggregate. Neutral-pass upsert.
  7. Housekeeping deletes delivered outbox rows older than 30 days.
  8. M6 statements that M7 changes: `HasUnfinishedCIRun` and `ScheduleStateOf` treat a `manual` waiting run as finished (KTD14); `LockPipeline` takes `FOR NO KEY UPDATE OF p` (KTD15); `NewEvent` accepts the kind `run_waiting`.
- **Patterns to follow:** `migrations/0003_git.sql`; `store/events.go` (lease claim, retry); `store/runs.go` (`NextRev`, `runCols`); `failSet` in `store/dispatches.go`; `conflict`, `affected`, `one`.
- **Test scenarios:**
  - Migrating an empty database creates every new table; migrating again changes nothing.
  - Two VM dispatches of one job with `target_name` `web-01` and the same hook: the second insert is a conflict. Two plain dispatches with no target and the same job and hook: the second is a conflict.
  - Deleting an agent that is the target of two finished dispatches of one job succeeds, and both rows keep their `target_name`.
  - Finishing a dispatch with a run sends `ci_run` with the run id. Inserting a finished skipped row sends nothing. Inserting a run sends `ci_run`.
  - Inserting a finished skipped row with NULL agent and resource succeeds after the snapshot's agent was deleted.
  - `HasUnfinishedCIRun` ignores a running CI run with `waiting_reason = 'manual'`, and `ScheduleStateOf` reports such a run finished.
  - The active-run list for the tick leaves out runs with `waiting_reason` set and includes completed runs with `status_stale` set; the full list includes waiting runs.
  - Requesting a cancel twice changes the row once.
  - `counter` for one run and prefix returns the same value twice; a second run gets the next value; the first value of a new prefix is the seed.
  - Outbox upsert with an unchanged state and description leaves `state_version`; a changed one raises it, makes the row due and clears `stopped_at` without touching `claimed_until`.
  - Two concurrent outbox claims: one gets the row. A claim after the lease expires gets it again. A claim skips a connection that is rate limited.
  - Marking delivered with a stale version leaves the row due.
- **Verification:** store tests pass against PostgreSQL 16; `migrate_test.go` lists the new tables and the admin grant count stays 15.

### U2. Claim, heartbeat, complete and watchdog

- **Goal:** M5's agent paths respect target membership, canceled claims, outputs and timeouts (KTD12, KTD13).
- **Requirements:** R17, R18, R22, R24, R46, R48, R50, R51.
- **Dependencies:** U1.
- **Files:**
  - `internal/server/store/dispatches.go`, `agents.go`, `dispatches_test.go`, `agents_test.go`
  - `internal/server/watchdog/watchdog.go`, `watchdog_test.go`
  - `internal/server/api/agentapi.go`, `agentapi_test.go`
  - `internal/protocol/protocol.go`
- **Approach:**
  1. Add the membership condition to `Claim` and `QueuedCandidates`.
  2. Change the lost-claim requeue in `Heartbeat` per R51.
  3. `Complete` takes outputs and applies the R50 mapping in its update.
  4. Add the watchdog steps per KTD12 and exclude outcome hooks from `FailPinnedToOffline`.
  5. `complete` passes outputs, enforcing the 64 KiB rule without refusing the request.
- **Patterns to follow:** `failWhere`; the step table in `watchdog.Pass`; `TestPollAndComplete` in `api/agentapi_test.go`.
- **Test scenarios:**
  - Covers AE6. A queued dispatch targeted at `web-01` in `production` is not offered after `web-01` re-registers without `production`, and the watchdog then fails it with `TargetRemoved`.
  - The same agent claims before any watchdog pass runs: the claim returns nothing.
  - A targeted dispatch whose resource row was deleted (`environment_resource_id` now NULL) is never claimed, and the watchdog fails it with `TargetRemoved`.
  - Covers AE18. A claimed, unstarted dispatch of a run with a cancel request ends `Canceled` on the lost-claim path, and a second agent cannot claim it.
  - A claimed, unstarted dispatch without a cancel request is still requeued.
  - An outcome hook dispatch pinned to an agent offline for 6 minutes stays queued; a lifecycle dispatch fails with `AgentLost`.
  - A queued lifecycle dispatch pinned to a disabled agent fails with `AgentDisabled`.
  - `complete` with `Canceled` after `timeout_at`, run not canceled: stored `Failed` with `TimedOut`. With a run cancel: stored `Canceled`.
  - `complete` with 70 KiB of outputs returns `204`, stores no outputs and adds an `OutputsDropped` warning.
  - `complete` with outputs `{"meta.version": "1.2"}` stores them.
- **Verification:** store, watchdog and agent API tests pass.

### U3. Compile rules

- **Goal:** the compiler enforces R20, R44, R45 and R53 and warns per R12 (KTD21), and exposes its task catalogue (KTD20).
- **Requirements:** R12, R20, R44, R45, R53.
- **Dependencies:** none.
- **Files:**
  - `internal/pipeline/schema/decode.go`, `validate.go`
  - `internal/server/compiler/compiler.go`, `compiler_test.go`, `testdata/negative/*`
- **Approach:**
  1. Hook `pool` and a deployment's `pool: server` become errors at their positions.
  2. An environment with `resourceName`, `resourceId` or `tags` and no `resourceType` sets `virtualMachine`.
  3. Step-name uniqueness covers all hooks of a deployment together.
  4. Timeout bounds per R53, with server jobs told apart by their pool.
  5. `rolling` without VM resources adds a warning.
  6. Add a read accessor for the catalogue.
- **Patterns to follow:** `b.errorf` and `b.l.Warnf` in `decode.go`; `compileFails` and the negative cases in `compiler_test.go` and `examples_test.go`.
- **Test scenarios:**
  - `deploy: { pool: linux, steps: … }` fails at the pool line.
  - A deployment with `pool: server` fails.
  - `environment: { name: prod, tags: web }` compiles as a VM deployment.
  - Two steps named `meta` in `preDeploy` and `deploy` fail.
  - `timeoutInMinutes: 361` on an agent job fails; `43200` on a server job compiles; `cancelTimeoutInMinutes: 61` fails.
  - `rolling` without resources compiles with one warning at the strategy.
  - Existing goldens do not change.
- **Verification:** compiler, schema and example tests pass.

### U4. Scheduler loop and run lifecycle

- **Goal:** the leader reconciles each run per KTD3 and carries it from `queued` to one result, with manual stages, fork waits and the cancel cascade.
- **Requirements:** R1, R2, R3, R6, R23, R24, R26, R38, R40, R43, R49, R51.
- **Dependencies:** U1, U2.
- **Files:**
  - `internal/server/scheduler/scheduler.go` (options, `Run`), `listen.go`, `reconcile.go`, `decide.go`, `results.go`, `cancel.go`
  - Tests: `scheduler_test.go`, `decide_test.go`, `results_test.go`
- **Approach:**
  1. The listener and tick per KTD3 steps 1 and 2.
  2. The reconcile transaction per KTD3 step 3, with the snapshot struct and a pure `decide` that returns actions.
  3. Run start: create stage and instance rows, mark running. Fork runs wait with `waiting_reason = 'fork'` (R26). A queued run with a cancel request completes per KTD14.
  4. Stage progression with the M10 check seam as a no-op step, the manual wait per KTD14 (R43, AS1), and results per R6.
  5. Cancel per KTD14 and R49.
  6. Finish: set the result, call `runs.Finished` in the same transaction (R38), recompute the status, and set `status_stale` when the recompute fails (KTD3 step 6).
  7. Failure counting per KTD3 step 5.
- **Execution note:** write `decide` test-first from table cases. Each case is a snapshot and its expected actions.
- **Patterns to follow:** `watchdog.Run` and `Pass`; `dispatcher/hub.go` reconnect loop; `runs/worker.go` options with zero defaults.
- **Test scenarios:**
  - A two-stage run whose stages each hold one job ends `Succeeded` after both dispatches succeed, and queues `run_finished`.
  - A stage with `dependsOn: []` starts beside the first stage.
  - A failed job skips the dependent stage under the default condition, and the run ends `Failed`.
  - A job with `continueOnError` that fails gives `SucceededWithIssues`.
  - Covers AE17. A manual last stage keeps the run `running` with `waiting_reason = 'manual'` and queues one `run_waiting` event. Starting it clears the reason and finishes the run. Canceling instead skips it.
  - Covers AE8. A cancel during a running job with a later `always()` stage: the running dispatch is flagged, the `always()` stage runs, the run ends `Canceled`.
  - A fork run is not started until authorized, and is canceled cleanly while waiting.
  - A queued run without a Plan completes `Failed`.
  - A reconcile that fails 10 times in a row finishes the run `Failed` with the internal error.
  - Nine failures, one successful reconcile, then nine more failures leave the run running, because the success reset the count.
  - A reconcile that fails with a deadlock or a unique violation does not raise the count.
  - Covers AE15. Two schedulers reconciling one run at once create each stage, instance and dispatch once.
- **Verification:** scheduler tests pass, including under `-race`.

### U5. Job instances, conditions, variables and messages

- **Goal:** ready instances become dispatches with complete job messages (KTD5 to KTD9).
- **Requirements:** R4, R5, R7, R8, R9, R10, R21, R22, R27, R28.
- **Dependencies:** U3, U4.
- **Files:**
  - `internal/server/scheduler/jobs.go`, `context.go`, `variables.go`, `message.go`, with tests
  - `internal/server/runs/create.go` (export the predefined builder)
- **Approach:**
  1. Contexts and the status provider per KTD5.
  2. Variables and counters per KTD6.
  3. Matrix and parallel throttling per KTD9.
  4. The message per KTD7, inserted with its dispatch.
  5. The placement re-check (R28) with the connection rule text from `runs/resolver.go`.
  6. Fork runs get empty `secrets` and `connections` (R27). A fork run's instance fails before dispatch, with the R47 message, when its resolved pool contains an agent that is a resource of any environment.
- **Patterns to follow:** `expr.Env` use in `template/expand.go`; `runs/resolver.go` connection check; `runs.predefined`.
- **Test scenarios:**
  - `dependencies.Build.outputs['meta.version']` in a job variable reads the value the dependency's dispatch reported.
  - `stageDependencies.Build.Compile.outputs['meta.version']` reads across stages.
  - A condition naming a job that is not a direct dependency fails the instance with an issue.
  - Covers AE7. A 4-leg matrix with `maxParallel: 2` never has more than two running dispatches; a failed leg does not stop legs 3 and 4; the job ends `Failed`.
  - A matrix leg variable beats a job variable of the same name.
  - A queue-time `build.buildid` does not replace `Build.BuildId`.
  - A root `$[ counter('v', 100) ]` gives 100 to every job and leg of the first run and 101 in the next run.
  - A step input naming a connection that was switched to `poll` after compile fails the instance with the connection rule message.
  - A `pool: $(poolName)` leg variable selects the pool; an unknown name fails the instance.
  - The stored message has `repositories` URLs with the dispatch id, steps numbered from 1 and disabled steps left out.
  - An authorized fork run with a plain job whose pool holds an environment's agent fails that job, and no dispatch is created. The same job in a pool without environment agents gets a dispatch.
- **Verification:** scheduler tests pass.

### U6. Server jobs

- **Goal:** `pool: server` instances advance in the reconcile per KTD10.
- **Requirements:** R11.
- **Dependencies:** U4.
- **Files:** `internal/server/servertasks/servertasks.go`, `servertasks_test.go`; `internal/server/scheduler/server.go`, `server_test.go`
- **Approach:** step function per KTD10; the scheduler stores progress and step records in `server_state`, applies the deadline, and ends the instance on cancel.
- **Patterns to follow:** the pure-function style of `cronrunner/cron.go`.
- **Test scenarios:**
  - `Wait@1` with `delayForMinutes: 0` succeeds in one reconcile.
  - `delayForMinutes: 5` waits; moving `until` into the past finishes it.
  - A job timeout shorter than the wait fails the job with `TimedOut`.
  - A cancel during the wait ends the job `Canceled`.
  - `ManualApproval@1` fails with the M10 message.
  - `delayForMinutes: abc` fails the step.
- **Verification:** servertasks and scheduler tests pass.

### U7. Deployment engine

- **Goal:** deployments run per KTD11.
- **Requirements:** R12, R13, R14, R15, R16, R17, R19, R21, R47.
- **Dependencies:** U2, U5.
- **Files:** `internal/server/scheduler/deploy.go`, `deploy_test.go`
- **Approach:**
  1. Resourceless lifecycle and outcome dispatches.
  2. Snapshot, early failures and batch size.
  3. Batch creation with the removed-target rule.
  4. Halt, skipped rows and outcome hooks.
  5. Outcome expiry and the fork rule (R47).
- **Execution note:** start from AE1 and AE2 as failing tests.
- **Patterns to follow:** `decide` actions from U4; `store` finished-row inserts from U1.
- **Test scenarios:**
  - Covers AE1. 10 targets at `25%` give batches of 3, 3, 3 and 1 in byte order of name; `Web-2` sorts before `web-10`.
  - Covers AE2. A failure in batch 2 creates one `on_failure` dispatch, skipped rows for batches 3 and 4, and the job ends `Failed` after the `on_failure` dispatch.
  - Covers AE3. A lost lifecycle dispatch queues `on_failure` for that agent; it runs when the agent returns before its `wait_until`; otherwise it becomes `Skipped` with an issue.
  - The last batch finishes after the instance start plus the job timeout: the `on_success` dispatches are created with a full wait and still run.
  - A target whose agent was deleted after the snapshot gets a `TargetRemoved` row with NULL agent and resource, and no `on_failure` dispatch.
  - Covers AE4. Tags with no match fail the job with the environment and tags, and no dispatch exists.
  - Covers AE5. A resourceless deployment whose `on_success` fails ends `Failed`, and the `on_success` dispatch was pinned to the lifecycle agent.
  - An offline enabled target fails the job with `target offline: web-03` before any dispatch.
  - A disabled target is left out with a warning.
  - A target deleted between batches is a failed target and halts the job.
  - `maxParallel: 4` with 10 targets gives 4, 4, 2; `runOnce` gives one batch of all targets.
  - A fork run's deployment job fails before any dispatch.
  - After a cancel during batch 2, no `on_failure` dispatch is created and later batches are skipped.
- **Verification:** scheduler tests pass.

### U8. Status ownership and outbox writes

- **Goal:** every run state change updates the owned status per KTD15.
- **Requirements:** R30, R31, R32, R37.
- **Dependencies:** U1.
- **Files:** `internal/server/gitprovider/statuses.go`, `statuses_test.go`; `internal/server/store/outbox.go`
- **Approach:**
  1. Read inputs under the status lock: runs of the pipeline on the commit, open pull requests whose head is the commit, neutral passes.
  2. Compute owner, platform state and description.
  3. Upsert the commit row and, on `ms-git-repos`, pull request rows.
  4. Drop due pull request target rows of older heads when `Record` stores a newer head.
- **Patterns to follow:** `Record` in `gitprovider/record.go`, which runs in the caller's transaction.
- **Test scenarios:**
  - Covers AE13. A failed push run then a passing pull request run on one head gives `succeeded` from the pull request run.
  - A failed pull request run then a passing push run gives `failed`.
  - A re-run of the failed pull request run that passes gives `succeeded`.
  - A failed push run and a newer neutral pass gives `neutral`.
  - Two pull requests on one head, one failed and one passed, give `failed`.
  - A state change that leaves the computed status the same does not raise `state_version`.
  - A compile-failed run gives `failed` with `Compile failed`.
  - A connection with `reportStatus` off writes no row; `generic-git` writes none.
  - A newer pull request head on `ms-git-repos` drops the due pull request row of the old commit and keeps its commit row.
  - A concurrent run creation and run completion on one commit end with the status of the later-committed state.
  - An auto-cancel by run creation and a reconcile of the canceled run that inserts a counter row run at once without a deadlock.
  - A same-repository pull request and a compile-failed fork pull request share a head: the status shows the same-repository result. A waiting fork run alone on a commit shows `pending`.
  - A recompute forced to fail at run completion sets `status_stale`; the next tick upserts the final state and clears the flag.
- **Verification:** gitprovider tests pass, including under `-race`.

### U9. Status delivery

- **Goal:** due rows reach the host per KTD16.
- **Requirements:** R33, R34, R35, R36.
- **Dependencies:** U8.
- **Files:**
  - `internal/server/gitprovider/status.go`, `statusworker.go`, `status_test.go`, `statusworker_test.go`, `kinds.go` (host-specific constants and the `PostStatus` switch only)
  - `internal/server/api/connections.go`, `connections_test.go`
- **Approach:**
  1. `PostStatus` per kind using the API bases and auth headers of `ListPulls`.
  2. Map platform states to host states per `docs/git-hosts.md` section 6.
  3. The worker loop per KTD16.
  4. Connection update hooks (credentials replaced, `reportStatus` off) and `statusState` on reads.
- **Patterns to follow:** `(*PullList).get` and `rateLimit` in `kinds.go`; `runs/worker.go` loop; the `fakeAPI` and round-trip fakes in `gitprovider` tests.
- **Test scenarios:**
  - Each kind posts to its documented path with its auth header, `ci/<statusName>` as name or context, the run link and the description cut to 140 characters.
  - `ms-git-repos` posts a pull request run to both the pull request and the commit.
  - Covers AE12. A `503` is retried after backoff; a `Retry-After` is honoured; a `401` stops the row with its error; 24 hours of failures stop it.
  - A GitHub `403` with `x-ratelimit-remaining: 0` waits for the reset and marks the connection rate limited.
  - GitLab: `pending` after `running` is sent as `running`; an equal state and description is skipped; a transition `400` counts as delivered.
  - A newer state arriving during a post leaves the row due, and the next post sends it.
  - One host hangs past the post timeout and one answers: the hanging connection is marked rate limited until its next due time, and the healthy connection's rows are delivered meanwhile.
  - Replacing credentials makes a stopped row due; switching `reportStatus` off deletes undelivered rows.
  - `GET /api/connections/{id}` shows `statusState` with the stopped count and last error.
- **Verification:** gitprovider and api tests pass.

### U10. Run hand-offs in `runs`

- **Goal:** run creation and the trigger worker do their M7 parts (KTD17, KTD18, R31).
- **Requirements:** R29, R31, R39, R52.
- **Dependencies:** U1, U8.
- **Files:** `internal/server/runs/create.go`, `worker.go`, `finished.go`, with tests
- **Approach:**
  1. Store `auto_cancel` on pull request runs and cancel older runs on creation.
  2. Cancel on close and merge at the closed pull request return in `worker.ref`.
  3. Upsert the neutral pass where a pull request's path filters exclude it, then recompute.
  4. Recompute the status for queued and compile-failed runs in `Create`.
  5. `finished` and `downstream` per KTD18.
  6. A `run_waiting` event runs `release` only (KTD14), using the store checks U1 changed.
- **Patterns to follow:** the `after` hook of `Worker.create`; `f.finish` in `worker_test.go`.
- **Test scenarios:**
  - Covers AE10. A second push to a pull request queues a run and requests cancel on the first. A close requests cancel and starts nothing.
  - A run whose file sets `autoCancel: false` is not canceled by a new push, even when the new run's file sets `autoCancel: true`. A close cancels the number's runs in every pipeline of the repository that have the flag on.
  - A batched push behind a CI run whose last stage is manual starts its `BatchedCI` run once that run waits, without anyone starting the stage.
  - A path-excluded pull request writes a neutral pass and a `neutral` status.
  - Covers AE14. A downstream trigger with `stages: [Build]` fires when the upstream run is `Failed` with `Build` succeeded, and not when `Build` failed.
  - A succeeded pull request run starts no downstream run.
  - A queued run writes a `pending` / `Queued` outbox row.
- **Verification:** runs tests pass.

### U11. REST routes

- **Goal:** users can cancel, authorize, start stages and read the timeline and statuses (KTD19).
- **Requirements:** R3, R25, R26, R34, R35, R41, R42.
- **Dependencies:** U1, U4, U8.
- **Files:** `internal/server/api/runs.go`, `timeline.go`, `server.go`, `runs_test.go`, `timeline_test.go`, `matrix_test.go`
- **Approach:** handlers in the `s.tx` and audit style; run-row lock first; matrix rows `"yyynnh"` for the three mutations and `"yyyynh"` for the timeline, each with a fresh target in its prep.
- **Patterns to follow:** `s.run` and `queueRun` in `api/runs.go`; `inProject`; `matrix_test.go` rows.
- **Test scenarios:**
  - Cancel on a running run answers `202`, sets the request and writes `run.cancel`. On a completed run, `409`. A second cancel, `202` with no change.
  - Authorize a waiting fork run: `200`, `run.authorize`. Authorize a non-fork run: `409`.
  - Start a waiting manual stage: `202`. A stage that is not waiting: `409`. An unknown stage: `404`.
  - A Viewer gets `403` on all three; a caller who cannot read the project gets `404`.
  - The timeline lists stages, instances and dispatches with hook, batch number, target and agent, and shows `canceling` for a flagged running dispatch.
  - `GET /api/runs/{id}` returns `gitStatus` entries with `delivery` `pending`, `delivered` or `failed`, and `waitingReason: fork` for a waiting fork run.
- **Verification:** api tests and the matrix test pass.

### U12. Server wiring

- **Goal:** `serve` runs the scheduler on the leader and the status workers on every replica (KTD20).
- **Requirements:** R1, R33, R40.
- **Dependencies:** U4, U9, U10.
- **Files:** `internal/server/cli/serve.go`, `serve_test.go`, `git_e2e_test.go`
- **Approach:** add the scheduler to the leader term and the status workers beside the trigger workers; pass the compiler's catalogue; relax the `queued` check in the M6 acceptance test.
- **Patterns to follow:** the leader term and `wg.Go` loops in `serve.go`.
- **Test scenarios:**
  - `TestServeGit` still stops within 10 s.
  - The M6 acceptance test passes with the scheduler running.
- **Verification:** cli tests pass.

### U13. Simulation and acceptance tests

- **Goal:** the roadmap Accept-when holds end to end.
- **Requirements:** Success Criteria; R16, R17, R30, R33, R34.
- **Dependencies:** U1 to U12.
- **Files:** `internal/server/scheduler/sim_test.go`, `internal/server/cli/scheduler_e2e_test.go`
- **Approach:** a simulation fixture with fake agents (KTD22) that drives a rolling deployment through claims, completions, an offline agent and a returning agent; a serve-level test with a fake host client.
- **Test scenarios:**
  - Covers AE1, AE2, AE3. A 10-target rolling deployment at 25% with a failure in batch 2 and a lost agent follows the halt rule and outcome placement.
  - Covers AE11, AE12. Through `serve`, a pull request run on a `github` connection posts `pending` then `success` on the head under `ci/<statusName>`; a scripted `503` is retried; a scripted `401` stops and shows on the run's `gitStatus`.
  - A dependent job's dispatch exists within 3 s of the `complete` that unblocked it.
  - With several hundred runs waiting on manual stages, one tick still takes well under 2 s, and those runs are not reconciled by it.
- **Verification:** the acceptance tests pass with `CI_REQUIRE_DB=1`.

### U14. Documentation

- **Goal:** the docs describe what M7 built and the TBDs it settled.
- **Requirements:** R42 and every settled TBD.
- **Dependencies:** U1 to U13.
- **Files:** `docs/api/rest.md`, `docs/api/agent-protocol.md`, `docs/deployment-strategies.md`, `docs/git-hosts.md`, `docs/yaml-reference.md`, `docs/expressions.md`, `docs/variables.md`, `docs/security.md`, `docs/rbac.md`, `docs/architecture.md`, `docs/roadmap.md`, `docs/tech-debt.md`, `docs/environments-and-approvals.md`, `docs/tasks/ManualApproval.md`, `docs/tasks/HttpRequest.md`, `docs/agents.md`, `docs/adr/0015-scheduler-reconcile-deployments-and-status-outbox.md`, `README.md`
- **Approach:**
  1. REST: the three routes, the timeline, status enums, `gitStatus`, `waitingReason`, `statusState`, `409` rows.
  2. Agent protocol: outputs shape and limit (non-secret output variables only; secret outputs go through `POST /dispatches/{id}/variables`), step `hook`, no `job.cycle`, new issue codes, the cancel-grace message.
  3. Deployment strategies: resolve the section 12 TBDs as decided here.
  4. YAML reference and expressions: compile rules, manual stages, `autoCancel` on close, counter per run, direct dependencies.
  5. Security: the fork policy. RBAC: routes and audit actions.
  6. Roadmap: M7 done; `ManualApproval@1` to M10; server `HttpRequest@1` to M12; fork deployments to M10.
  7. Tech debt rows TD-47 to TD-51; TD-31 stays open (needs a live host).
  8. ADR 0015 marked implemented.
- **Test expectation:** none -- documentation only; the brand and SPDX lint run in the gates.
- **Verification:** docs match the code; lint passes.

---

## Verification Contract

Every command runs through `scripts/dev.sh` in Git Bash with `MSYS_NO_PATHCONV=1`, with the `pipelines-testdb` container running.

| Gate | Command | Pass |
|---|---|---|
| Format | `scripts/dev.sh sh -c 'gofmt -l .'` | no output |
| Modules | `scripts/dev.sh go mod tidy -diff` | no diff; no new module |
| Tests | `scripts/dev.sh make test` with `CI_REQUIRE_DB=1` | passes, including the M5, M6 and M7 acceptance tests |
| Race | `scripts/dev.sh go test -race ./internal/server/scheduler/... ./internal/server/servertasks/... ./internal/server/gitprovider/... ./internal/server/runs/... ./internal/server/store/... ./internal/server/api/... ./internal/server/watchdog/... ./internal/server/cli/...` | passes |
| Lint and cross | `scripts/dev.sh make lint cross` | vet, staticcheck, licence, brand and SPDX pass |
| Windows vet | `scripts/dev.sh sh -c 'GOOS=windows go vet ./...'` | passes |
| Image | `docker build -f deploy/server.Dockerfile .` | builds |

## Definition of Done

- Every unit's verification holds, and every gate above passes in one run.
- Each shortcut in code carries a `shortcut: <limit>, <when to upgrade> (TD-nn)` comment with a matching `docs/tech-debt.md` row (TD-47 to TD-51).
- No third-party CI product name appears outside `docs/migration/` and `internal/server/gitprovider/kinds.go`.
- No code from abandoned approaches is left in the diff.
- The docs in U14 match the code. ADR 0015 is marked implemented.
- Nothing is committed (user direction until M15).
