# ADR 0015: The leader reconciles each run from its rows, deployments roll out as pinned dispatches, and statuses leave through an outbox

> Status: accepted; implemented in milestone M7 (`migrations/0004_scheduler.sql`,
> `internal/server/scheduler`, `internal/server/servertasks`, `internal/server/gitprovider`,
> `internal/server/store`, `internal/server/runs`, `internal/server/watchdog`,
> `internal/server/api`).

This record explains how the server carries a queued run to its result: how the leader decides what to start next, how a deployment rolls out in batches and stops, how pinned work stays with the right agent, and how each run state reaches the git host. It is for anyone changing the scheduler, deployments, cancel, or status reporting. The deployment rules are in [deployment-strategies.md](../deployment-strategies.md); the status rules are in [git-hosts.md](../git-hosts.md#5-status-reporting); the leader and the claim are [ADR 0006](0006-scheduler-leader-skip-locked.md) and [ADR 0013](0013-agent-registration-claims-and-liveness.md); the status outbox was chosen in [ADR 0009](0009-report-run-status-to-git-hosts.md).

**Status:** Accepted (2026-10-22)

## Context

- Since M6, runs are created `queued` with a compiled Plan ([ADR 0011](0011-plan-format.md)) and pinned commits ([ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md)). Nothing starts them.
- One replica at a time is the leader (`pg_try_advisory_lock`). A new leader must continue every run from the database with no hand-over, so every scheduling step must be idempotent ([ADR 0006](0006-scheduler-leader-skip-locked.md)).
- Agents claim dispatches with `FOR UPDATE SKIP LOCKED` on any replica and report `complete` there. The watchdog on the leader fails lost dispatches and enforces timeouts ([ADR 0013](0013-agent-registration-claims-and-liveness.md)). These paths write dispatch rows without the scheduler.
- A rolling deployment must never start batch `k+1` after a failure in batch `k`, even across a leader change ([deployment-strategies.md](../deployment-strategies.md#6-the-halt-rule)).
- A git host can be slow or down. Runs must not wait for it ([ADR 0009](0009-report-run-status-to-git-hosts.md)).
- Scale: about 500 agents, a few hundred active runs, VM deployments of up to about 200 targets. Go dependencies: the standard library and `pgx/v5`.

## Decision

**Reconcile loop**

- The leader reconciles one run at a time. A reconcile is one transaction: it locks the run row (`FOR UPDATE`), reads the run's stages, jobs and dispatches, computes the next actions with a pure function of those rows and the clock, writes them, recomputes the run's git status when the run started, completed, changed its waiting reason or started its first job, and commits.
- The loop wakes on `NOTIFY mz_run, '<runId>'` and on a 2 s tick that sweeps every `queued` or `running` run except those waiting only for a person (fork authorization or a manual stage), which have no timer and wake on their own triggers. The sweep after a listener reconnect and at the start of a leader term includes them. Database triggers send the notification when a dispatch of a run finishes, whoever finished it (the agent, the watchdog or the scheduler), when a run is created, and when a cancel, an authorization or a manual stage start is written. A lost notification costs at most one tick.
- Every time the reconcile compares or writes uses the database clock, so a deadline one leader wrote means the same to the next.
- API writers that change a run (cancel, authorize, start a stage) update the run row, so they serialize with the reconcile through the row lock. Agent and watchdog writes do not take the run lock. A reconcile that read a dispatch before it finished only waits, and the finish wakes another reconcile.
- Every action is decided from rows that already exist: batch `k` exists when dispatches with `batch_no = k` exist; a stage started when its row says so. Unique indexes on stages per run, job instances per stage, and dispatches per job instance, hook and target name are the backstop: a repeated create fails its transaction, and the next reconcile sees the rows.
- A reconcile that fails for one run is logged and retried on the next tick. After 10 consecutive failures, not counting canceled contexts, deadlocks, serialization failures and unique violations, the run is failed with an internal error, so one bad run cannot wedge the loop. A reconcile that commits resets the count.

**State**

- Every stage of the Plan gets a `run_stages` row when the run starts, with status `pending`, `waiting`, `running` or `completed`, and a waiting reason (`manual` in M7; checks, approvals and locks add theirs in M10).
- Every job instance gets a `run_jobs` row when the run starts: one per plain job, one per matrix leg, one per parallel slot. The row holds the instance's status, result, deadline, a VM deployment's target snapshot and batch size, and a server job's progress.
- Dispatches keep the M5 statuses `queued`, `running` and `finished`. The server adds the results `Skipped` and `Canceled`. "Canceling" stays a running dispatch with `cancel_requested_at` set. New columns tie a dispatch to its job instance, hook (`job`, `lifecycle`, `on_failure`, `on_success`), batch, target resource and target name, and hold its outputs and an outcome hook's wait deadline.
- Results roll up as the worst of the parts, from `Canceled` through `Failed` and `SucceededWithIssues` to `Succeeded`; `Skipped` parts do not count. A run with a cancel request, from a user or an auto-cancel, ends `Canceled` whatever its parts' results.
- The transaction that gives a run its final status also queues its `run_finished` event ([ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md)).

**Jobs and server jobs**

- A ready job instance whose condition is true becomes a dispatch with its pool, demands, timeouts and job message. Matrix and parallel instances get a dispatch only while fewer than `maxParallel` instances of the job are running.
- Conditions and `$[ ]` values are evaluated on the leader with the expression engine. They see direct dependencies only. `counter()` reads and increments a row per pipeline and prefix inside the reconcile transaction, so a rolled-back reconcile uses no number, and stores the value it read for the run, so every job of the run reads the same number.
- A `pool: server` job never becomes a dispatch. The reconcile advances it: `Wait@1` stores the time it may continue, and the tick moves it on, since a running run with no waiting reason is swept on every tick. Its progress lives in its row, so a new leader continues the wait.

**Deployments**

- A deployment without VM resources is one lifecycle dispatch on its pool that runs `preDeploy`, `deploy`, `routeTraffic` and `postRouteTraffic`.
- A VM deployment snapshots its targets when it starts: the resources that carry all its tags, narrowed by `resourceName` or `resourceId`, sorted by the bytes of their names, with disabled agents left out. It fails before any dispatch when no target is left or an enabled target is offline. It sizes batches by `maxParallel`, creates the lifecycle dispatches of one batch pinned to each target's agent, in that agent's pool, and waits until every one is final. A target whose resource is gone or moved when its batch is created gets a row that is already `Failed` with `TargetRemoved`, so the halt rule applies. A failure creates `Skipped` rows for every later batch and one `on_failure` dispatch per failed target that an agent can still claim. Success of the last batch creates one `on_success` dispatch per target.
- Outcome hooks are always separate dispatches pinned to the agent that ran the target's lifecycle dispatch, or else the agent it was pinned to, with or without VM resources. One is created only when the job defines that hook, and none after a cancel, for a lifecycle dispatch no agent claimed or pinned, for a target whose resource is gone, or for a target that failed because its agent is disabled. They wait for their agent for one job timeout after they are queued. The watchdog's 5-minute pinned-offline rule applies only to lifecycle dispatches. An expired `on_failure` dispatch is `Skipped`; an expired `on_success` dispatch fails with `AgentLost`.
- A dispatch with a target can be claimed only by an agent that is still that environment resource's agent. The claim checks the membership in the same statement that checks the pin, keyed on the dispatch's target name, which deleting the resource does not clear. The watchdog fails a queued dispatch whose target was removed or now belongs to another agent with the issue code `TargetRemoved`, and a queued lifecycle dispatch pinned to a disabled agent with `AgentDisabled`. A token without an environment therefore cannot take over that environment's pinned work by re-registering an agent name.

**Status reporting**

- The transaction that changes a run's state also computes the one status of the pipeline on the reported commit, by the ownership rules of [git-hosts.md](../git-hosts.md#53-one-status-when-several-runs-share-a-commit). The run creation and neutral-pass paths of M6 do the same. When the computed state or description changed, it upserts the `git_status_outbox` row, raises `state_version` and makes the row due. A recompute that fails rolls back to a savepoint and marks the run stale; the tick recomputes stale runs, completed ones included.
- Status workers on every replica claim due rows with `FOR UPDATE SKIP LOCKED`, set a 60 s lease and commit before posting. Each post has a 20 s timeout. After the post a row is marked delivered only for the `state_version` it posted. The retry table, the 24-hour stop and the GitLab forward-only rule are those of [git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox).
- Workers look for due rows every second, and a status change on their own replica wakes them at once, the same way the trigger queue workers wait ([ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md)). A stopped row is due again after the next state change or a token replacement.

**Cancel and forks**

- A cancel marks the run. The reconcile skips not-started work whose condition does not allow it, cancels the queued dispatches of work it stops, asks running ones to stop through the heartbeat, and ends server jobs; work whose condition holds under `canceled()` goes on. No outcome hook is created after a cancel. The watchdog's cancel grace still fails a dispatch that does not stop.
- With `pr.autoCancel` on, a new pull request run, a close and a merge mark the pipeline's unfinished earlier runs of that pull request canceled.
- A run from a fork is not started until a user with `runs.queue` authorizes it. Its jobs receive no secrets and no service connections, and until M10 none of them ran on an environment's agent: its deployment jobs failed before any dispatch, and so did a job whose pool held an environment's agent when the job started. ADR 0018 replaced this rule with the environment checks and a fork rule in the claim. Its result never overrides another pull request's status on a shared commit before it is authorized.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Event handlers per transition (dispatch finished, stage finished, …) | Medium | A lost or repeated event skips or doubles a step; every handler needs its own dedup. The reconcile reads the truth every time. |
| Every replica schedules, with the run row lock | Medium | Rejected in [ADR 0006](0006-scheduler-leader-skip-locked.md): contention and ordering bugs across stages and batches. |
| Advance the run inside `complete` on the agent's replica | Medium | Puts scheduling on the claim path of every replica and duplicates the leader's timers (waits, deadlines). |
| No stage or job rows; derive state from the Plan and dispatches | Low | Skipped and waiting stages, matrix throttling and timelines would need a replay of the Plan on every read. |
| A dispatch status enum with `canceling`, `canceled`, `skipped` | Medium | Rewrites the M5 claim, heartbeat and watchdog queries for no new behaviour; results already carry it. |
| Outcome hooks inside the lifecycle dispatch for deployments without resources | Low | Two placement rules; the halt and lost-agent rules and the timeline would differ by deployment kind. |
| A goroutine per server job | Low | A leader change loses the timer; rows survive it. |
| Fail an agent's pinned work at re-registration only | Low | Misses an admin removing a resource; the claim-time membership check covers both. |
| Compute the status in the worker at post time | Medium | Coalescing by `state_version` and "post only when the computed status changes" need the decision where the state changes ([ADR 0009](0009-report-run-status-to-git-hosts.md)). |
| Post statuses synchronously from the reconcile | Low | A slow host stalls scheduling; rejected in [ADR 0009](0009-report-run-status-to-git-hosts.md). |

## Consequences

**Positive**

- A leader can stop between any two statements and the next one continues with no duplicate stage, job, batch or hook.
- The halt rule holds by construction: batch `k+1` is created only by a reconcile that saw every batch-`k` dispatch final and none failed.
- Pinned deployment work stays with an agent the environment still lists, whatever the agent's registration does.
- Git hosts see one status per pipeline and commit, and a host outage never delays a run.

**Negative**

- The 2 s sweep reads every active run. Its cost grows with the number of active runs and needs a measured limit.
- Scheduling throughput is one transaction per run change on one process ([ADR 0006](0006-scheduler-leader-skip-locked.md)).
- An outcome hook may wait up to the job's timeout for an agent that never returns.
- A run waits for a person when it comes from a fork, even when the fork's author is trusted.
- Status ownership reads the pipeline's runs on a commit on every state change; commits with many runs make that read longer.

## Revisit when

- The sweep or one reconcile approaches the 2 s tick: sweep only runs with a due timer, or partition the scheduler by project.
- Stage or job re-runs are added: attempts need new instance rows and an attempt column.
- Approvals and locks arrived in M10 (ADR 0018): the waiting reasons `approval` and `lock`, and lock release when a stage's jobs are final.
- GitHub check runs replace commit statuses on GitHub (TD-29).
