# ADR 0018: Environment checks gate a stage inside the reconcile, approvals are records with their own decisions, and an environment lock is one row per holder

> Status: implemented in milestone M10. Refines [ADR 0004](0004-checks-on-environments.md) and [ADR 0015](0015-scheduler-reconcile-deployments-and-status-outbox.md).

This record explains how M10 evaluates an environment's checks before a stage starts, how approvals are stored, decided and expired, how the exclusive lock is held and handed on, and how the claim keeps a fork run's work off other environments' agents. It is for anyone changing the scheduler's stage gate, the approvals routes, `ManualApproval@1`, the claim or the environment checks routes. The user-facing rules are in [environments-and-approvals.md](../environments-and-approvals.md); the routes are in [api/rest.md](../api/rest.md).

**Status:** Accepted (2026-10-22); implemented in M10, with the refinements listed under "As built"

## Context

- ADR 0004 put checks on environments, never in YAML, with four kinds: `branch_control`, `required_template`, `approval` and `exclusive_lock`. It left open the waiting state, the lock model and how a wait ends.
- Since M7 the reconcile calls a stub stage gate, `checkStage`, that always passes (ADR 0015). Stage and run waiting reasons exist, with `manual` and `fork` only. The 2 s tick sweeps every unfinished run except those waiting only for a person (TD-47).
- Since M7 a stage stopped by the scheduler already has an issue surface: `completeStage` writes the issue onto the stage's unfinished job instances (`run_jobs.issues`), as a stage condition error does. `runs.diagnostics` holds compile results and the errors of a run that could not run.
- A fork run's work is kept off environments' agents by two M7 stopgaps that check the pool only when a job starts. An agent that joins an environment while the dispatch is queued can still claim it (TD-53).
- The plan ([2026-10-22-1655](../plans/2026-10-22-1655-feat-environment-checks-and-approvals-plan.md)) settles the product rules: stage status stays `waiting` with new reasons `approval` and `lock`; checks run in stored order; one check of each kind per environment; `ManualApproval@1` uses the same records and routes; the approve and reject routes are gated at `*.read`; `runLatest` reaches only the same pipeline; a lock wait has no timeout of its own; a trigger-started run has no requester (TD-59).
- Scale: about 500 agents, a few hundred active runs, about 150 environments, a few hundred protected deployments a day. Go dependencies follow [architecture.md](../architecture.md) section 4; M10 needs nothing beyond the standard library and `pgx/v5`.

## Decision

**Check configuration**

- Checks are rows in `environment_checks` (id, environment, `ordinal`, `kind`, `config` JSON), unique per environment by `ordinal` and by `kind`. `POST /api/environments/{id}/checks` replaces the whole list in one transaction, under the environment row's lock, and writes one `environment.checks.update` audit row with the old and new lists. `{id}` is numeric only.
- A new pure package, `internal/server/checks`, decodes each kind's config with unknown fields refused, fills the approval defaults (`minApprovals` 1, `allowRequester` false, `timeoutMinutes` 1440, at most 43200), and checks roles against the role matrix. The handler resolves `approverUsers` by username in its transaction. Any problem answers `422` and leaves the stored list unchanged. The stored config is the normalized one, so `GET` returns what the gate reads.
- The `checks` count on `GET /api/environments` is deferred to the web UI (M14), whose environment badge is its only consumer.

**Stage gate**

- The gate runs in the reconcile's `opStartStage` step, inside the run's transaction, replacing `checkStage`. `decide()` stays pure: it sends a `waiting` stage with reason `approval` or `lock` back to `opStartStage` on every pass, and a canceled run still skips a waiting stage (R19).
- The gate takes the distinct environments the stage's deployment jobs name, in first-named order, resolved in the run's project, and reads their current checks in one query on every evaluation (R7). It evaluates each environment's checks in stored order, whatever their kinds. The verdict is pass, wait, fail or skip.
- `branch_control` matches the run's full `Build.SourceBranch` against the entries with the trigger glob, exported from the compiler. An entry without `refs/` means `refs/heads/<entry>`. The trigger's short-ref matching is not reused: it would let a tag named `main` pass `refs/heads/main`. A redeploy is judged on the branch it copied from its source run.
- `required_template` passes only when a template the Plan records came from a declared repository resource (never `self`), named as configured, at a path in `paths`, pinned to a ref that matches `refs`. A repository pinned by SHA never passes.
- A stored config that no longer decodes fails the check. The gate fails closed.
- A failed `branch_control` or `required_template` check completes the stage `Failed` through the existing `completeStage` path: its unfinished job instances end `Skipped` and carry the error issue, which names the environment, the check kind and the reason. A failed stage fails the run, since a run's result is the worst of its stages. No approval is created and no lock is taken.
- At an `approval` check the gate reads the stage's newest approval for that environment that is not `canceled`. None: it creates one, with a snapshot of the check's config and `expires_at` = now + `timeoutMinutes`, and the stage waits. Pending and not due: the stage waits. Pending and due: the gate expires it (below) and skips the stage, whose instances carry the warning "approval expired". Approved: next check. Rejected: the stage and run fail, as for a failed check.
- When a stage waits for approval and its environment no longer has an approval check, the gate cancels the pending approval and moves on (R13).
- A waiting stage stores its reason and `waiting_environment_id`, the environment it waits on. That column feeds the git status text and the lock queue.

**Approvals**

- `approvals` holds one row per run, stage and environment (kind `environment`), or per server job instance and step (kind `manual`): status `pending`, `approved`, `rejected`, `expired` or `canceled`, the config snapshot, `created_at` and `expires_at`. A partial unique index allows one live environment approval per stage and environment, and one manual approval per job and step, so a repeated create by a new or overlapping leader fails its transaction.
- `approval_decisions` holds one row per approval and user, with the decision and comment. Its primary key makes a second decision by the same user a `409`.
- The requester is the run's `requested_by_user_id`, read from the run row that the approve transaction locks. The approval does not copy it.
- `POST /api/approvals/{id}/approve` and `…/reject` (route gate `*.read`): a caller who cannot read the run's project gets `404`. A reject without a comment gets `400` before any transaction. The transaction locks the run row, then the approval row, the same order the reconcile uses. Then, in order:
  - Every caller gets `409` when the approval is not pending, is past `expires_at` on the database clock, or its run has a cancel request.
  - Environment kind: `403` without `releases.approve` in the run's project; `403` when the caller's effective role in that project (a new `Principal.RoleIn`) is not in `approverRoles` and their username is not in `approverUsers`; `409` "self-approval is not allowed for this environment" when `allowRequester` is false and the caller is the requester.
  - Manual kind: `403` when the caller has no `releases.approve` and is not in `approvers`; `409` for the requester when `allowApproversToApproveTheirOwnRuns` is false.
  - The decision is inserted. Approves that reach `minApprovals` make the approval `approved`; one authorised reject makes it `rejected`. The `approval.approve` or `approval.reject` audit row is written in the same transaction. Refusals are audited as `access.denied` by the existing error path.
- `GET /api/approvals` lists, newest first, the approvals of runs in projects the caller can read, filtered by status, with `kind` and `project`.
- Expiry has one writer, a store statement that sets `expired` and inserts the `approval.expire` audit row (no actor) in one statement. The leader's reconcile calls it: the gate for an environment approval, the `ManualApproval@1` step for its own. Every pending approval belongs to an unfinished run that the 2 s tick reconciles, so expiry lands within one tick of `expires_at`. There is no watchdog step for it.
- `store.FinishRun` cancels the run's pending approvals and deletes its lock rows, so every path that ends a run, `giveUp` included, frees what the run held. Completing a stage cancels that stage's pending approvals.

**Exclusive lock**

- `environment_locks` holds one row per held lock: the environment is the primary key, with the holder's stage and run. One holder per environment is a database invariant.
- An `exclusive_lock` check only notes its environment; the gate probes the noted locks after every other check of every environment passed. The lock is available to stage S of run R when no other stage holds it, and no stage of an unfinished, uncanceled run waits for it with `waiting_reason = 'lock'` and a smaller (run id, stage id). Waiters are the `run_stages` rows themselves; there is no waiter table.
- After every check of every environment has passed, the gate takes all the stage's locks in one `INSERT`. A stage that waits holds no lock (R15). Only the leader writes lock rows and it reconciles one run at a time, so probe and insert cannot race on one leader. During a leader overlap the primary key fails the second insert, and the whole reconcile rolls back (a unique violation is not counted as a failure).
- A stage that cannot take a lock waits on the first unavailable environment. A stage that needs several locks therefore queues on one at a time.
- `completeStage` deletes the stage's lock rows: the lock is released when all its jobs are final.
- `lockBehavior` is the compiled stage value (stage, else root, else `sequential`). Under `sequential` the probe serves waiters oldest first. Under `runLatest`, each reconcile of a stage that waits for a lock requests a cancel of the older runs of the same pipeline whose stages wait for that lock, with `FOR UPDATE SKIP LOCKED`, no actor and no audit row. A run that holds the lock is never canceled this way.

**Waking**

- Approval and lock waits stay on the existing 2 s tick. A decision, an expiry, a check change or a lock release takes effect at the run's next tick reconcile, so within about 2 s, which meets R18. No trigger, notification or release message is added.
- A run whose only unfinished work is approval waits (plus manual waits and the stages after them) gets `runs.waiting_reason = 'approval'` (R39). `TickRunIDs` keeps such runs in the sweep; `fork` and `manual` runs still leave it. The `run_waiting` event is queued when the reason enters `manual` or `approval`, so a CI batch behind a release that waits for a person is released, as for manual stages.
- A lock-waiting stage sets no run waiting reason.

**ManualApproval@1**

- In a `pool: server` job the step creates a `manual` approval on its first pass, stores its id in the job's progress, and waits on the tick like `Wait@1`. `expires_at` is the step's start plus the step timeout, capped by the job deadline.
- Approved: the step succeeds. Rejected: the step and job fail. Due: the step expires the approval itself, then fails under `onTimeout: reject` or succeeds under `resume`. A run cancel cancels the approval and ends the step `Canceled`.
- An `approvers` entry that names no user is ignored, with a warning issue on the job instance: server steps have no log.

**Forks (closes TD-53)**

- The M7 rules that fail every fork deployment, and a fork job whose pool holds an environment's agent, are removed.
- A fork run's dispatch stores `fork_environments`, the ids of the environments its stage deploys to (empty for a stage that deploys nowhere). `QueuedCandidates` and `Claim` refuse an agent that is a resource of any environment outside that set. The test runs in the claim statement after the agent row's `FOR SHARE` lock. Registration updates that row before it rewrites the agent's environments, so a claim and a re-registration are ordered: no agent holds fork work across a change of its environments.
- A fork job fails when it starts if its pool has agents but none the rule allows, with a message that names the rule (`PoolHasForkAgent` replaces `PoolHasEnvironmentAgent`). A pool with no agent reports no failure, so the job waits for an agent like any other.
- A queued fork dispatch pinned to an agent the rule bars would wait forever, since queued time is not timed (TD-48). The existing watchdog step that fails queued dispatches whose target is no longer their agent's resource (`FailTargetRemoved`) also fails these: the fork rule is part of the claim's membership test it reuses. They fail with `TargetRemoved` and the step's one message, reworded to name both causes. The halt rule then applies (TD-62).

**Status and timeline**

- `StatusRuns` adds the first waiting stage in plan order (approval before lock) with its environment name, and whether an environment approval of the run expired. A running run with no job running and such a stage posts pending `Waiting for approval: <env>` or `Waiting for lock: <env>`. A completed pull request run with an expired approval, other than `Canceled`, posts failure `Approval expired`.
- The reconcile also recomputes the status when a stage's status or waiting reason changed, not only the run's.
- The timeline's job instances gain `issues`, read from the existing `run_jobs.issues`, so a check failure or an expiry shows on the stage's jobs. A stage's `waitingReason` takes `manual`, `approval` or `lock`. The run answer's `waitingReason` takes `approval`.

**Schema**

- Migration `0007_checks.sql`: `environment_checks`, `approvals`, `approval_decisions`, `environment_locks`; `approval` added to the run waiting reasons and `approval`, `lock` to the stage waiting reasons; `run_stages.waiting_environment_id`; `dispatches.fork_environments`. No trigger and no new issues column.

## As built

M10 follows the decision above, with these refinements:

- The `checks` count on `GET /api/environments` (plan R5) moved to M14.
- The gate probes the locks after all other checks, whatever the lock check's stored position, so a stage never waits for a lock before its approval exists.
- A fork job fails at start only when its pool has agents and none the fork rule allows; an empty pool waits.
- A queued fork dispatch pinned to a barred agent fails through the existing `FailTargetRemoved` pass, whose message now covers both causes; there is no separate watchdog step.
- `POST /api/runs/{id}/stages/{name}/start` starts only a stage that waits for a manual start; a stage that waits for an approval or a lock answers `409`.
- The issues the gate writes: `environment '<name>': branch_control: <branch> matches none of <entries>`, `environment '<name>': required_template: <closest miss>`, `environment '<name>': approval <id> was rejected by <user>: <comment>` (errors), and `environment '<name>': approval <id> expired` (a warning). `ManualApproval@1` fails with `approval <id> was rejected by <user>: <comment>` or `approval <id> expired: nobody responded in time`, and an unknown approver adds the warning `approvers: '<name>' names no user, so it is ignored`.
- Shortcuts tracked in [tech-debt.md](../tech-debt.md): TD-59 (no requester for trigger-started runs), TD-60 (waits on the 2 s tick), TD-61 (one lock at a time), TD-62 (a fork deployment to a shared VM fails late).

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Checks injected into the Plan as server jobs | Medium | A YAML edit or a redeploy rewrite could move or drop them (plan, ADR 0004). |
| A separate checks loop | Medium | Races with the reconcile over the same stage rows. |
| An `approvals` trigger that sends `NOTIFY ci_run`, with approval-waiting runs taken off the tick through `runs.waiting_reason` | Medium | Hand-off under 1 s instead of about 2 s, and idle approval waits would cost nothing. Not needed for R18 or the 3 s target; it adds a trigger, a notify on check replace and a separate expiry sweep. The cost kept: each waiting run is one cheap reconcile per tick, which adds to the TD-47 sweep (TD-60). |
| A lock release notification to the next waiter | Low | Same trade: the tick already hands a freed lock on within about 2 s. |
| Expire approvals in a watchdog step every 15 s | Low | A second writer and a 15 s delay. Every pending approval's run is on the tick, so the reconcile expires it within one tick. |
| Waiter rows in `environment_locks` (holder and waiters in one table) | Medium | `run_stages` already records each waiting stage and its environment. A holders-only table keeps one holder per environment by its primary key. |
| `pg_advisory_lock` or an in-memory lock table on the leader | Low | Lost on connection loss or leader change, and the API cannot see who holds a lock. |
| Take the lock at its stored position | Low | A stage could hold the lock while it waits for a later approval, against R15. |
| A `run_stages.issues` column | Low | `completeStage` already writes a stopped stage's issue onto its job instances (`run_jobs.issues`), as condition errors do since M7. Showing those issues in the timeline is enough. |
| Check issues in `runs.diagnostics` | Low | Run-level with no stage link, and it holds compile results and run failures; an expired approval skips a stage without failing the run. |
| Checks as a JSON array on the environment row | Low | The API and ADR 0004 already promise check ids and `environment_checks` rows. |
| Copy the requester onto the approval | Low | The run row has it and the approve transaction locks that row. |
| A route gate of `releases.approve` on approve and reject | Low | A user listed in `ManualApproval@1` `approvers` without that permission could not respond. |
| A second inbox for `ManualApproval@1` | Medium | Splits what approvers see; the roadmap asks for one inbox and response API. |
| Trigger short-ref matching for `branch_control` | Low | A tag named like an allowed branch would pass. |
| Fail a fork run's barred VM target when targets are snapshotted, plus a new watchdog step | Medium | The claim already refuses the agent, and the existing target-removed watchdog step fails the dispatch within one pass. The cost: other targets of the same batch may already have run. |
| Check the fork rule in Go after the claim, or only at registration | Low | The first races the claim; the second misses an admin edit of the environment's resources. |
| A `waiting_approval` stage status | Low | The plan and migration 0004 keep `waiting` with a reason; "Pending Approval" is a UI label. |

## Consequences

**Positive**

- No YAML, redeploy or fork run can reach a protected environment's jobs without passing its checks: the gate reads the environment's current checks inside the run's transaction, and the claim enforces the fork rule in SQL.
- Approvals, decisions and locks are rows. A leader change loses no wait, and two leaders cannot put two holders on one lock or create one approval twice.
- A decision, an expiry and a lock hand-off all take effect through the reconcile the run already gets, with no new trigger, notification or watchdog step.
- TD-53 is closed, and the two M7 fork stopgaps are removed.
- The timeline now shows job instance issues, including M7's stage condition errors.

**Negative**

- Every run that waits for approval or a lock is reconciled every 2 s. At a few dozen waiting runs this is a few dozen extra reconciles per tick of a few milliseconds each, but it adds to the TD-47 sweep (TD-60).
- A decision or a lock release takes up to about 2 s to act on, not under 1 s.
- A stage that needs several locked environments queues on one lock at a time, so a newer stage can take a lock it will need later.
- A trigger-started run has no requester, so the self-approval rule cannot refuse anyone for it (TD-59).
- A fork deployment to a VM that also belongs to another environment fails at the watchdog's next pass, after other targets of its batch may have run.
- A check's issue shows on the stage's job instances, not on the stage itself.

## Revisit when

- The tick sweep nears 2 s, or a hand-off under 1 s matters: add an `approvals` status trigger and a lock release `NOTIFY`, and take approval-only runs off the tick (TD-60, TD-47).
- Teams deploy one stage to several locked environments and see it overtaken: queue a stage on every lock it needs.
- The web UI needs a stage-level issue field (M14): derive it from the stage's job instance issues, or add one then.
- Git identities map to users: give trigger-started runs a requester (TD-59).
- Approver notifications are added: reuse the `git_status_outbox` pattern, a row per approval and recipient.
- New check kinds arrive (business hours, external status queries): add them to `internal/server/checks` and the gate's kind switch.
