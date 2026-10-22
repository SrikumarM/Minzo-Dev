---
title: Environment Checks and Approvals - Plan
type: feat
date: 2026-10-22
topic: environment-checks-and-approvals
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Environment Checks and Approvals - Plan

## Goal Capsule

- **Objective:** A deployment to a protected environment happens only when the environment's own rules allow it: an allowed branch, the vetted template, and a person with the right role who did not queue the run themselves. One deployment at a time holds the environment. No deployment job, fork pull request or redeploy can get around these rules. A plain job reaches an environment's agents only through their pool, so pools stay the trust boundary for plain jobs (docs/security.md).
- **Means:** the M7 scheduler's stage gate evaluates the checks stored on the environment, inside the reconcile the run already gets; approvals and locks are rows; the claim enforces the fork rule in SQL (KTD1, KTD4, KTD5, KTD10, [ADR 0018](../adr/0018-environment-checks-approvals-and-locks.md)).
- **Product authority:** docs/roadmap.md "M10: Environment checks and approvals" (items 1 to 5 and its Accept-when), then ADR 0018 for mechanism, then the design pages listed under Sources. The user directed this run to go ahead without questions and to cut anything the roadmap's M10 items and Accept-when do not justify, with the least new code. Decisions those pages left open are settled here from the docs and the M1 to M9 code, and each one names its source. The web UI (M14), secrets (M11) and plugin tasks (M12) are not active scope.
- **Execution profile:** Work happens on `main`. Build and test only through `MSYS_NO_PATHCONV=1 scripts/dev.sh ...` in the `golang:1.27` container, with the `pipelines-testdb` (PostgreSQL 16) and `pipelines-tests3` (SeaweedFS) test containers on network `pipelines-dev`, using tmpfs and no host mount. Any Docker volume or data folder lives under `bin/` in the repo. Go dependencies stay within docs/architecture.md section 4 (stdlib, pgx/v5, yaml, golang.org/x/crypto, golang.org/x/sys, aws-sdk-go-v2); M10 needs nothing beyond stdlib and pgx/v5. Every shortcut gets a `// shortcut: <limit>, <when to upgrade> (TD-nn)` comment and a docs/tech-debt.md row: TD-59 to TD-62 are reserved for this plan, and the next free number is TD-63. Third-party CI product names appear only in docs/migration/ and internal/server/gitprovider/kinds.go. Once M10 is complete, commit it and push to `origin main` (user-directed).
- **Stop conditions:** a gate in the Verification Contract fails and cannot be fixed inside this plan's scope; or a fix needs a Go dependency outside docs/architecture.md section 4.
- **Open blockers:** none.

---

## Product Contract

Product Contract preservation: changed: R5 deferred to M14 (user-directed least-code cut; its only consumer is the M14 environment badge). R10, R18, R26, R28, R40 and actor A4 reworded to the ADR 0018 mechanism with no scope change: expiry happens in the leader's reconcile, not a watchdog step; a stopped stage's issue lives on its job instances; a server step's warning is an instance issue because server steps have no log. R9 tightened to a template the pipeline extends, as docs/yaml-reference.md states, so an included-but-unused template cannot satisfy the check (doc review, security). The planning questions are resolved by KTD1, KTD7, KTD10 and KTD12.

### Summary

Admins store an ordered list of checks on each environment: `branch_control`, `required_template`, `approval` and `exclusive_lock`. Before a stage that deploys to that environment starts, the scheduler runs the checks. A failed check fails the stage. An approval holds the stage until enough authorised people decide. A held lock makes the stage wait, or, under `runLatest`, cancels older waiting runs. People decide approvals through `/api/approvals`, which also serves `ManualApproval@1` in `pool: server` jobs. A fork run's work may reach an environment's agent only through that environment's checks, and the claim enforces this.

### Problem Frame

Since M7 every deployment passes the stage gate unchecked. Any branch, any YAML and any user who can queue a run can deploy to `production`. Since M9 any Release Manager can redeploy without a second pair of eyes. The rules the docs promise exist only on paper: the production check list in examples/environment-checks/production.json, the Developer who gets `403`, the self-approval `409`, and the feature branch stopped by branch control. Today the only control is who may push to the repository.

Two M7 stopgaps cover the gap and cost something. Every deployment job of a fork run fails outright, whatever the environment. A fork run's plain job fails whenever its pool holds any environment's agent. The pool is checked only when the job starts, so an agent that joins an environment while the job waits in the queue can still take fork code (TD-53). `ManualApproval@1` fails every step that uses it. The git host status vocabulary already reserves `Waiting for approval`, `Waiting for lock` and `Approval expired`, but nothing produces those states.

### Key Decisions

- **The gate lives in the scheduler's reconcile, not in a separate service or in YAML.** The M7 `checkStage` hook already sits where a stage starts, and the reconcile reads its state from rows every time, so approvals and locks survive a leader change. Rejected: checks injected into the Plan as server jobs, because a YAML edit or a redeploy rewrite could move them; a separate checks loop, because it would race with the reconcile. Source: ADR 0004, ADR 0015, ADR 0018, architecture.md "Checks" row. Governs R6, R18.
- **Stage status stays `waiting`, with new waiting reasons `approval` and `lock`. There is no `waiting_approval` status.** ADR 0015 and the M7 status values in docs/api/rest.md settled this, and migration 0004 encodes it. The "Pending Approval" label stays a UI string. Governs R11, R14, R39.
- **Checks run in the stored order, and the server never reorders them by kind.** architecture.md and ADR 0004 say "in the environment's configured order". The reference order is advice in the docs. This closes the environments-and-approvals.md open item. Governs R3.
- **`POST /api/environments/{id}/checks` replaces the whole list, and `{id}` is numeric only.** docs/api/rest.md says that "array position becomes `ordinal`" and that the M5 environment routes take only an id. The name-addressed example in environments-and-approvals.md is corrected. Governs R1.
- **At most one check of each kind per environment.** With that rule, one approval per stage and environment is unambiguous, and the reference order stays meaningful. Governs R2, R11.
- **Approval config takes safe defaults, needs at least one approver list, and names users by username.** These follow the proposal in environments-and-approvals.md section 10 and the shipped example. Usernames cannot change through the API. The 30-day cap matches the server-job wait ceiling. Governs R2.
- **A pending approval keeps the config it was created with.** A check edit applies to stages that have not started, like resource edits apply to jobs that start after them (environments-and-approvals.md section 2). Governs R7, R11.
- **Approvals gain a `canceled` status.** A run cancel, a `runLatest` cancel or a removed check must take the approval out of the inbox. Deleting the approval would lose its audit trail, and `expired` would misreport the cause. Governs R13, R16, R19.
- **The requester is the run's requesting user only.** A run started by a push, pull request, schedule or pipeline trigger has none: since M6, the code stores no user for these runs, and git identities are not mapped to users. So for those runs the self-approval rule has no one to refuse. This is a shortcut (TD-59). Governs R24.
- **The approve and reject routes are gated at `*.read`. The handler applies the per-kind rules.** `ManualApproval@1` lets a listed user without `releases.approve` respond (docs/tasks/ManualApproval.md), and a route-table gate on `releases.approve` would make that impossible. Environment approvals still require `releases.approve` first (R22), so the Developer `403` holds. docs/rbac.md changes to match. Governs R21, R22, R28.
- **`ManualApproval@1` uses the same approval records and routes, with its own rules.** Roadmap item 3 asks for "the approvals inbox and its response API". A second inbox would split what approvers see. Governs R27 to R33.
- **`runLatest` reaches only the same pipeline's runs.** One environment serves many pipelines, and one team's `runLatest` must not cancel another team's release. Governs R16.
- **A lock wait has no timeout of its own.** The holder releases the lock when its jobs are final, and job timeouts bound that time once its jobs are claimed; a holder job still queued is untimed (TD-48), so canceling the holder's run is then the bound. A run cancel or `runLatest` ends the wait early. This closes the environments-and-approvals.md open item. Governs R17.
- **A fork run reaches an environment's agent only through that environment's checks, enforced at claim time.** Roadmap item 4 replaces both M7 blanket failures with the checks, and TD-53 asks for the claim-time check. A plain job uses no environment, so it passes no checks and stays off every environment's agents. Governs R34 to R36.

```mermaid
stateDiagram-v2
    [*] --> pending: stage reaches approval check
    pending --> pending: approve, count below minApprovals
    pending --> approved: approve reaches minApprovals
    pending --> rejected: any authorised reject
    pending --> expired: leader reconcile, past expiresAt
    pending --> canceled: run canceled, runLatest, check removed, or stage completed
    approved --> [*]: next check (lock), then stage runs
    rejected --> [*]: stage and run failed
    expired --> [*]: stage skipped
    canceled --> [*]: stage skipped or check gone
```

### Actors

- A1. Admin: holds `environments.manage` and sets each environment's checks.
- A2. Release Manager: holds `releases.approve` and decides approvals listed for their role or name.
- A3. Developer: queues runs and pushes branches. Holds no `releases.approve`, so cannot decide an environment approval, but may respond to a `ManualApproval@1` that lists them.
- A4. Scheduler (leader): runs the stage gate, creates approvals, takes and releases locks, and expires approvals in its reconcile.
- A5. Agent: claims dispatches. For fork runs, the claim decides which agents may take them.

### Requirements

**Check configuration**

- R1. `GET /api/environments/{id}/checks` (`*.read`) returns an environment's checks in order. `POST /api/environments/{id}/checks` (`environments.manage`) replaces the whole list, and array position becomes the order. Both routes take a numeric `{id}`, and both judge permission in the environment's project, as the M5 environment routes do.
- R2. A replace is refused with `422 unprocessable` when it has an unknown kind, a config that breaks its kind's schema in docs/environments-and-approvals.md section 3, two checks of one kind, an `approval` with no `approverRoles` and no `approverUsers`, an `approverUsers` entry that names no user, or `timeoutMinutes` over 43200. Omitted approval fields default to `minApprovals` 1, `allowRequester` false and `timeoutMinutes` 1440.
- R3. Checks are evaluated in their stored order, whatever their kinds.
- R4. Each replace writes one `environment.checks.update` audit row with the old and the new list.
- R5. Deferred to M14: each item of `GET /api/environments` carries `checks`, the number of checks the environment has (see Scope Boundaries).

**Stage gate**

- R6. When a stage is ready to start, the scheduler evaluates the checks of every environment its deployment jobs name, environment by environment in the order the jobs first name them. The stage starts only when every check passes. A stage that names no environment, or whose environments have no checks, starts as it does today.
- R7. The gate reads each environment's current checks every time it evaluates. A started stage is never checked again.
- R8. `branch_control` passes when `Build.SourceBranch` matches an `allowedBranches` entry, with the wildcard rules of triggers. A pull request run's branch is `refs/pull/<n>/head`, so it passes only when an entry matches that ref. A redeploy is judged on its source run's branch.
- R9. `required_template` passes when the Plan records a template file the pipeline extends (`extends: true`) whose path is in `paths`, read from the repository resource named `repository` and pinned at a ref that matches an entry in `refs`. A template from the pipeline's own repository never satisfies it. A redeploy is judged on the record it copied.
- R10. A failed `branch_control` or `required_template` check fails the stage and the run before any job starts. The stage's jobs end `Skipped` and carry an issue that names the environment, the check kind and the reason.
- R11. At an `approval` check the scheduler creates one approval for the run, stage and environment. The approval takes a snapshot of the check's config, and `expiresAt` is its creation time plus `timeoutMinutes`. The stage waits with `waitingReason: approval` until the approval is decided.
- R12. An approved approval moves the stage on to its next check. A rejected one fails the stage and the run. An expired one skips the stage with the issue "approval expired", and later stages follow their conditions.
- R13. When a stage that waits for approval is evaluated again and its environment no longer has an approval check, the stage moves on and its pending approval becomes `canceled`.
- R14. At an `exclusive_lock` check the stage takes the environment's lock if no other stage holds it, and keeps the lock until all its jobs are final. While another stage holds the lock, the stage waits with `waitingReason: lock`.
- R15. A stage takes every lock its environments need in one step, or none, so a waiting stage never holds a lock.
- R16. `lockBehavior` is the stage's value, otherwise the root value, otherwise `sequential`. Under `sequential`, a freed lock goes to the waiting stage of the oldest run. Under `runLatest`, when a stage starts to wait for a lock, the older runs of the same pipeline that wait for that lock are canceled the way `pr.autoCancel` cancels runs, with no actor and no audit row.
- R17. A lock wait ends only when the lock is free, the run is canceled, or `runLatest` cancels it.
- R18. A waiting stage moves on within about 2 seconds of the decision or release it waited for, on the scheduler's tick.
- R19. A run cancel skips a stage that waits for approval or a lock, whatever its condition, and the stage's pending approval becomes `canceled`.

**Approvals API**

- R20. `GET /api/approvals` lists, newest first and paginated, the approvals of runs in the projects the caller can read, filtered by `status` (`pending`, `approved`, `rejected`, `expired`, `canceled`). Each item carries the fields docs/api/rest.md shows plus `kind` (`environment` or `manual`) and `project`. A `manual` item names its job instead of an environment.
- R21. `POST /api/approvals/{id}/approve` and `…/reject` take `{"comment": …}`, and a reject without a comment gets `400 bad_request`. A caller who cannot read the run's project gets `404 not_found`. A success answers `200` with the approval and its decisions.
- R22. An environment approval applies the rules of docs/environments-and-approvals.md section 5, in that order. Without `releases.approve` in the run's project the caller gets `403`. A caller not in `approverRoles` (judged by their effective role in the run's project) or `approverUsers` gets `403`. The run's requester gets `409`, with "self-approval is not allowed for this environment", while `allowRequester` is false. A second decision by the same user gets `409`. Every caller gets `409` once the approval is not pending or the run was asked to cancel.
- R23. An approve adds one decision, and the approval becomes `approved` when the decisions reach `minApprovals`. One authorised reject makes it `rejected`, whatever approves came before.
- R24. A run's requester is the user who queued it manually or asked for the redeploy. A run started by a trigger has no requester (TD-59).
- R25. Each decision writes an `approval.approve` or `approval.reject` audit row in the transaction that records the decision, with the run, stage, environment or job, decision and comment. Each expiry writes `approval.expire` with no actor. Each refused attempt writes `access.denied`.
- R26. The leader's reconcile marks a pending approval `expired` once `expiresAt` has passed, within one 2 s tick.

**ManualApproval@1**

- R27. In a `pool: server` job, `ManualApproval@1` creates a pending `manual` approval and the job waits. The approval is listed and decided through R20 and R21.
- R28. A holder of `releases.approve` in the run's project may respond, and so may a user named in `approvers`. That input is a comma-separated list of usernames, and an entry that names no user is ignored, with a warning issue on the job instance. Anyone else gets `403`.
- R29. With `allowApproversToApproveTheirOwnRuns: false` (the default is `true`), the run's requester (R24) gets `409`, holders of `releases.approve` included.
- R30. One approve makes the step succeed and the job goes on. One reject fails the step, and the job fails.
- R31. The step's or the job's timeout bounds the wait, and `expiresAt` shows that deadline. When the timeout passes the approval becomes `expired`. With `onTimeout: reject` the step fails. With `onTimeout: resume` it succeeds.
- R32. A run cancel ends the wait. The step ends `Canceled` and the approval `canceled`.
- R33. `notifyUsers` is required (an empty string is allowed) and is shown on the approval. Nothing is sent: email and webhook notification remain later add-ons.

**Runs from forks (TD-53)**

- R34. The M7 rules that fail every deployment job of a fork run, and a fork run's job whose pool holds an environment's agent, are removed. A fork run's deployment passes through its stage's checks like any run.
- R35. A fork run's dispatch can be claimed only by an agent whose every environment is used by the dispatch's stage, checked in the claim itself. An agent that joins an environment after the job started cannot take the job. This closes TD-53.
- R36. A fork run's job fails when it starts if its pool has agents but none that R35 allows, with a message that names the rule. A pool with no agent reports no failure, so the job waits for an agent like any other.

**Status and run state**

- R37. When no job of a run is queued or running and one of its stages waits for approval, the run posts pending with `Waiting for approval: <environment>`. When stages wait only for locks, it posts `Waiting for lock: <environment>`. The first waiting stage in plan order names the environment.
- R38. A pull request run in which an approval expired posts failure with `Approval expired` when it completes. Other runs report their result as usual.
- R39. A run whose only unfinished work is stages that wait for approval, plus waiting manual stages and the stages after them, has `waitingReason: approval`.
- R40. The run timeline shows each stage's `waitingReason`, and each job instance's issues, so the issue of a stage stopped by a check shows on its jobs. `GET /api/runs/{id}` shows the run-level `waitingReason`.

**Documents**

- R41. The design pages, API references, RBAC, security, YAML reference, task page, runbook, roadmap, architecture and tech-debt pages describe what M10 built. Each open item this plan settles is closed where it was raised. TD-53 is marked resolved, and TD-59 and any later shortcut are added. A decision record covers the gate, approvals and locks.

### Key Flows

- F1. Production release with approval and lock
  - **Trigger:** a run of `main` reaches `Deploy_production`, which deploys to `production` with the four reference checks.
  - **Actors:** A4, A2, A5
  - **Steps:** branch control passes; required template passes; the approval is created and the stage waits; the git status shows `Waiting for approval: production`; a Release Manager approves; the stage takes the lock, waiting first if another run holds it; the deployment jobs start; the lock is released when they are final.
  - **Outcome:** the release runs once, after one authorised decision, and holds the environment alone.
  - **Covered by:** R6, R8, R9, R11, R12, R14, R16, R18, R22, R23, R37
- F2. Refused decisions
  - **Trigger:** a pending production approval.
  - **Actors:** A3, A2, A1
  - **Steps:** a Developer approves and gets `403`; the Release Manager who queued the run approves and gets `409`; an Admin not listed gets `403`; each refusal is audited.
  - **Outcome:** the approval stays pending until an allowed person decides.
  - **Covered by:** R21, R22, R24, R25
- F3. Feature branch stopped
  - **Trigger:** a run of `refs/heads/feature/x` reaches `Deploy_production`.
  - **Actors:** A4
  - **Steps:** branch control fails; the stage and run fail with an issue that names the branch; no approval is created, no lock is taken, and no job is dispatched.
  - **Covered by:** R6, R8, R10
- F4. Manual approval in a server job
  - **Trigger:** a `pool: server` job reaches `ManualApproval@1`.
  - **Actors:** A4, A3, A2
  - **Steps:** a `manual` approval appears in the inbox; a listed user or a `releases.approve` holder responds; the step succeeds or fails; or the timeout applies `onTimeout`.
  - **Covered by:** R27 to R33
- F5. Fork pull request run
  - **Trigger:** an authorized fork run has a build job and a deploy stage.
  - **Actors:** A4, A5
  - **Steps:** the build job's dispatch is offered only to agents in no environment; the deploy stage runs its environment's checks, and `branch_control` on `refs/heads/*` fails it.
  - **Covered by:** R34, R35, R36, R8

### Acceptance Examples

- AE1. **Covers R22, R25.** Given approval 512 is pending for `production` with `approverRoles: [release_manager, admin]`, when Developer `dev.tan` approves, then the answer is `403 forbidden`, the approval stays pending, and an `access.denied` row is written.
- AE2. **Covers R22, R24.** Given `rm.lee` queued run 1234 by hand and `allowRequester` is false, when `rm.lee` approves its approval, then the answer is `409 conflict` with "self-approval is not allowed for this environment".
- AE3. **Covers R12, R14, R23.** Given the same approval with `minApprovals: 1`, when Release Manager `rm.ong` approves, then the approval is `approved`, the stage takes the `production` lock, and its deployment jobs start.
- AE4. **Covers R8, R10.** Given `allowedBranches: [refs/heads/main, refs/heads/release/*]`, when a run of `refs/heads/feature/x` reaches the production stage, then the stage and run fail with an issue that names `refs/heads/feature/x` and `production`, and no approval or dispatch exists.
- AE5. **Covers R22.** Given only `release_manager` is in `approverRoles`, when an Admin who is not in `approverUsers` approves, then the answer is `403 forbidden`.
- AE6. **Covers R23.** Given `minApprovals: 2` and one approve, when a second authorised user rejects, then the approval is `rejected` and the run fails.
- AE7. **Covers R12, R26, R38.** Given a pull request run whose approval has `timeoutMinutes: 1`, when two minutes pass, then the approval is `expired`, the stage is `Skipped`, and the run posts failure with `Approval expired`.
- AE8. **Covers R14, R16, R37.** Given pipeline `app` runs 40 and 41 under `sequential`, with 40 holding the `production` lock, then 41 waits and posts `Waiting for lock: production`. When 40's stage completes, 41 takes the lock.
- AE9. **Covers R16.** Given runs 41 and 42 of `app` wait for the `production` lock, when run 43 of `app` starts to wait under `runLatest`, then 41 and 42 are canceled. A waiting run of pipeline `api` is not.
- AE10. **Covers R19, R22.** Given a stage that waits for approval 512, when the run is canceled, then the stage is skipped, 512 becomes `canceled`, and a later approve gets `409 conflict`.
- AE11. **Covers R9.** Given `refs: [refs/tags/v*]`, a pipeline that extends `pipelines/dotnet-iis.yml@templates` pinned to `refs/tags/v3.2.0` passes. The same pipeline pinned to `refs/heads/main` fails. A template copied into the pipeline's own repository fails.
- AE12. **Covers R28, R30.** Given `ManualApproval@1` with `approvers: dba.lim`, when Developer `dba.lim` approves, then the step succeeds. When Developer `dev.tan` approves instead, the answer is `403 forbidden`.
- AE13. **Covers R31.** Given `onTimeout: resume` and a step `timeoutInMinutes: 1`, when nobody responds, then the approval is `expired` and the step succeeds.
- AE14. **Covers R35.** Given a queued fork run job in a pool that holds build agent `b-01` (in no environment), when agent `web-01` of that pool registers into `production`, then `web-01` cannot claim the job and `b-01` can.
- AE15. **Covers R34, R8.** Given an authorized fork pull request run that deploys to `staging` (no checks) and to `production` (`branch_control` on `refs/heads/main`), then the staging deployment runs and the production stage fails at branch control.
- AE16. **Covers R2.** Given a list that holds two `approval` checks, or an `approverUsers` entry `nobody`, when it is posted, then the answer is `422 unprocessable` and the stored list is unchanged.
- AE17. **Covers R24, R22.** Given `rm.lee` redeploys run 1180, when `rm.lee` approves the redeploy's production approval, then the answer is `409 conflict`.

### Success Criteria

- Roadmap Accept-when: an end-to-end test drives a real server, database and agent. In it a Developer's approve gets `403`, a self-approval is refused, a Release Manager's approve releases the stage, and a feature branch is blocked by branch control.
- Store and scheduler tests prove the gate, approval and lock rules against the `pipelines-testdb` container, including a leader change while a stage waits.

### Scope Boundaries

- Deferred for later:
  - The web UI screens: approvals inbox, checks editor and badges (M14), together with `canApprove`, `cannotApproveReason` and the `project` and `runId` filters (web-ui.md A8).
  - R5, the `checks` count on `GET /api/environments` (M14). Its only consumer is the environment badge; docs/api/rest.md moves its promise to M14.
  - Email and webhook notification of approvers.
  - Mapping a git host identity to a user, so that trigger-started runs have a requester for the self-approval rule (TD-59).
  - New check kinds such as business-hours windows or external status queries, and per-project delegated control of checks (ADR 0004 "Revisit when").
  - `GET /api/approvals/{id}`, and withdrawing a decision already given.
  - Creating an environment at agent registration, and several `--environment` flags in `ci-agent configure` (environments-and-approvals.md open items outside M10).
- Outside this milestone: `HttpRequest@1` in server jobs (M12), secrets for jobs (M11), and the `Environment.Id` variable.
- Considered and not built:
  - A timeout for lock waits: the holder's job timeouts bound the wait (Key Decisions).
  - Server-enforced check order: the docs' reference order stays advice (Key Decisions).
  - Treating an Admin as an implicit approver: the section 5 table refuses an unlisted Admin.
  - A `NOTIFY` trigger on approval decisions and a lock-release notification: the 2 s tick meets R18 (ADR 0018). Revisit with TD-60 when the tick sweep nears 2 s.
  - A watchdog step that expires approvals: every pending approval belongs to a run on the tick, so the reconcile is the one writer (ADR 0018).
  - Lock waiter rows: `run_stages` already records each waiting stage and its environment (ADR 0018).
  - A `run_stages.issues` column: `completeStage` already puts a stopped stage's issue on its job instances (ADR 0018).
  - A second watchdog step, with its own message, for a queued fork dispatch pinned to a barred agent: the fork rule joins the claim's membership test (KTD10), so the existing target-removed step already fails such a dispatch; its message is reworded to cover both causes. ADR 0018 is amended to match.
  - Failing a barred fork VM target when targets are snapshotted: the claim refuses the agent and the watchdog fails the dispatch (ADR 0018, TD-62).
  - Under `runLatest`, stopping an older run that reaches a freed lock before a newer waiter is reconciled: the newer run still deploys after it, so the environment ends on the latest code. Revisit if teams see the extra older deploy as harm.
  - Counting the user who started a manual stage as the requester: R24 names only the user who queued or redeployed. Revisit with TD-59.
  - A per-reconcile cache of a stage's environment ids: the lookup is one indexed query per stage start or fork dispatch.

### Dependencies / Assumptions

- The M7 reconcile and its 2 s tick carry the gate. A decision, an expiry, a check change or a lock release takes effect at the run's next tick reconcile.
- Usernames cannot change through the API, so `approverUsers` and `approvers` entries keep naming the same person.
- The compiler already records every template file it reads, with the alias of its repository, so `required_template` needs no compiler change.
- The compiler checks literal `ManualApproval@1` inputs against internal/server/tasks/manifests/ManualApproval.yaml (`notifyUsers` required, `onTimeout` a pick list), case-insensitively, but leaves defaults unfilled and skips values that hold a macro. So the server step fills the manifest defaults, compares values case-insensitively and fails on a macro value that is not allowed, as `Wait@1` does for `delayForMinutes`.

### Sources / Research

- Roadmap and design: docs/roadmap.md (M10, Verification steps 4, 7 and 9), docs/environments-and-approvals.md, docs/adr/0004-checks-on-environments.md, docs/adr/0015-scheduler-reconcile-deployments-and-status-outbox.md, docs/adr/0018-environment-checks-approvals-and-locks.md, docs/adr/0005-redeploy-guard-plan-rewrite.md, docs/tasks/ManualApproval.md, docs/runbooks/approve-production-release.md, examples/environment-checks/production.json.
- Contracts: docs/api/rest.md (approvals, environment checks, errors, status values), docs/rbac.md (`releases.approve`, `environments.manage`, route gates, audit events), docs/security.md (pull requests from forks), docs/git-hosts.md sections 5.1 and 5.2, docs/deployment-strategies.md section 10, docs/yaml-reference.md (`lockBehavior`, server jobs), docs/artifacts-and-redeploy.md "What still runs", docs/web-ui.md (inbox and waited time, for later).
- Tech debt paid: TD-53. Added: TD-59 to TD-62 (KTD15).

---

## Planning Contract

### Key Technical Decisions

- KTD1. **The gate is `rc.gate` in `internal/server/scheduler/gate.go`, called from `do(opStartStage)` in place of the `checkStage` stub.** `decide()` stays pure. A `waiting` stage whose `WaitingReason` is `approval` or `lock` goes back to `opStartStage` on every pass, after the existing canceled-run skip (R19). The gate returns pass, wait (reason and environment id), fail (message) or skip. A wait writes the stage only when its reason or environment changed, so `snapshot.same()` ends the pass loop. Source: ADR 0018 "Stage gate".
- KTD2. **Waiting predicates key on `run_stages.waiting_reason`, never on `started_by_user_id` alone.** In `decideStage` a waiting stage re-enters the gate when it was started by a user or waits for approval or a lock. In `snapshot.waitingReason()` a stage blocks the run when it waits for `manual` and nobody started it, or waits for `approval`; any approval-blocked stage makes the run `approval`, else `manual` (R39). A lock-waiting stage never sets a run waiting reason, so its run stays on the tick. Without this, a lock-waiting run would read as `manual` and leave the tick, and the lock queue would stall.
- KTD3. **A stage stopped at the gate completes through `completeStage`, which gains a separate result for its unfinished job instances.** Check failure and reject: stage `Failed`, instances `Skipped` with the error issue (R10, R12). Expiry: stage and instances `Skipped` with the warning "approval expired". `opSkipStage` and `opCompleteStage` pass the same result twice. `opFailStage` (a condition error) keeps failing its instances. The issue lives on `run_jobs.issues`; there is no stage issue column (ADR 0018).
- KTD4. **Approvals are `approvals` and `approval_decisions` rows, with expiry as one store statement.** The ADR 0018 schema, partial unique indexes and lock order (run row, then approval row) apply. The requester is read from the locked run row (`RequestedByUserID`). Expiry is one statement that sets `expired` and inserts the `approval.expire` audit row with no actor; only the gate (environment kind) and the `ManualApproval@1` step (manual kind) call it, both inside the leader's reconcile (R26).
- KTD5. **`environment_locks` holds holders only; waiters are `run_stages` rows.** A waiting stage stores `waiting_reason = 'lock'` and `waiting_environment_id`. An `exclusive_lock` check probes at its stored position: available when no other stage holds the lock and no stage of an unfinished, uncanceled run with a smaller (run id, stage id) waits for it. After every check of every environment passes, one `INSERT` takes all the stage's locks (R15). Under `runLatest`, each reconcile of a lock-waiting stage requests a cancel of older same-pipeline runs that wait for that lock, in one `UPDATE ... FOR UPDATE SKIP LOCKED`, with no actor or audit row (R16). A unique violation during a leader overlap rolls the reconcile back and is not counted (`counts()` already exempts `23505`). Source: ADR 0018 "Exclusive lock".
- KTD6. **One store helper releases what a stage or a run holds.** It cancels pending approvals and deletes lock rows for a stage, or for the whole run. `completeStage` calls it for its stage. `store.FinishRun` calls it for the run, so `giveUp`'s `EndUnfinished` path cannot leak a lock. On a gate pass, the stage's leftover pending approvals are canceled before its locks are taken (R13).
- KTD7. **No new trigger or notification: approval and lock waits stay on the 2 s tick.** `TickRunIDs` keeps runs whose waiting reason is `approval`; `fork` and `manual` runs still leave it (TD-60). `HasUnfinishedCIRun` and `ScheduleStateOf` treat `approval` as they treat `manual`, and `opWait` queues `run_waiting` when the reason enters `manual` or `approval`, so a batch or schedule behind a release that waits for a person moves on (ADR 0018 "Waking").
- KTD8. **Approve and reject are one handler on routes gated at `*.read` with project scope.** It reads the approval with its run's project (404 when unreadable), refuses a reject without a comment with `400` before any transaction, then locks the run row and the approval row and applies, in order: not pending, past `expires_at` on the database clock, or a run cancel request (`409`); then the per-kind rules of R22 or R28 and R29; then inserts the decision with `ON CONFLICT DO NOTHING` (no row: `409` second decision), updates the status (R23) and writes the audit row. `rbac.Principal.RoleIn(project)` returns the effective role with the same rule as `Can`. Refusals reach `access.denied` through the existing `Server.fail`; their error text names the approval id.
- KTD9. **`ManualApproval@1` is a branch of `advanceServer` placed before the deadline case.** The step record's `servertasks.Progress` gains `ApprovalID`. On each look: a run with a cancel request cancels the approval and ends the step `Canceled`, whatever the job's condition (R32); no approval yet creates one with `expires_at` = the step's start plus its timeout, capped by the job deadline; due expires it and applies `onTimeout` (R31); approved succeeds; rejected fails with the decider and comment. The deadline case then times the job out as before. `servertasks.Step` stays pure and loses its M10 stub.
- KTD10. **The fork rule joins `targetOf`, the claim's membership predicate.** `dispatches.fork_environments` is NULL for a non-fork dispatch and the stage's environment ids (possibly empty) for a fork run's. `targetOf` adds "no `fork_environments`, or the agent is a resource of no environment outside it", so `QueuedCandidates`, `Claim` and the watchdog's `FailTargetRemoved` share it with one edit. The claim already locks the agent row `FOR SHARE`, and registration upserts that row before it rewrites the agent's environments, so the two are ordered (R35). `rc.dispatch` sets the column for fork runs. `store.PoolHasForkAgent` replaces `PoolHasEnvironmentAgent` in `rc.pool` (R36). Migration 0007 sets `fork_environments = '{}'` on queued dispatches of fork runs, which M7 allowed only for plain jobs, so no fork dispatch crosses the upgrade unrestricted.
- KTD11. **Branch entries are normalized to full refs when stored, and matched with the compiler's glob.** `internal/server/checks` turns an entry without `refs/` into `refs/heads/<entry>` at validation, so `GET` returns what the gate reads. `compiler/match.go` exports its `glob` as `Glob`; the trigger's `shortRef` is not reused, because a tag named `main` would then pass `refs/heads/main`. A stored config that no longer decodes fails its check (fail closed).
- KTD12. **Status and timeline read existing rows.** `store.StatusRuns` gains the first waiting stage's reason and environment name (approval before lock, then plan order, only while no job is running) and whether an environment approval of the run expired. `describe()` checks the waiting case before the "Queued" and "running" cases, and the expired case first among completed results, after `Canceled` and before `Succeeded`, for a completed pull request run that was not canceled. `reconcile` also recomputes when a pure `snapshot.statusWait()` (the same rule over the snapshot, keyed by environment id) differs between the first and last pass. The timeline's job instances gain `issues`.
- KTD13. **`store.StartManualStage` starts only a stage with `waiting_reason = 'manual'`.** Otherwise a `runs.queue` holder could "start" a stage that waits for approval, which writes a false `run.stage.start` audit row. The route's existing `409` answers it.
- KTD14. **The check list lives in a small pure package, `internal/server/checks`.** It decodes each kind with unknown fields refused, enforces one check per kind, fills the approval defaults and limits, checks roles with `rbac.Matrix.Known`, and evaluates `branch_control` and `required_template` against a run's branch and Plan. The API and the scheduler both use it; usernames are resolved by the handler with `store.UserByName`. architecture.md already reserves the name.
- KTD15. **Tech debt.** TD-59: trigger-started runs have no requester (`runs/create.go`). TD-60: approval and lock waits poll on the 2 s tick (`store.TickRunIDs`). TD-61: a stage that needs several locked environments queues on one lock at a time (`scheduler/gate.go`). TD-62: a fork deployment to a VM that also belongs to another environment fails at the watchdog's next pass, after other targets of its batch may have run (`store/dispatches.go targetOf`). Each gets its `// shortcut:` comment and a docs/tech-debt.md row.

### High-Level Technical Design

Where M10 touches the system:

```mermaid
flowchart TB
  API[api: checks routes, approvals inbox, approve/reject] --> CH[checks: validate, branch, template]
  API --> ST[(store: environment_checks, approvals, approval_decisions, environment_locks)]
  SCH[scheduler reconcile: opStartStage -> gate] --> CH
  SCH --> ST
  SRV[scheduler advanceServer: ManualApproval@1] --> ST
  SCH -->|fork_environments| DSP[(dispatches)]
  CLM[dispatcher claim: targetOf + fork rule] --> DSP
  WD[watchdog: FailTargetRemoved] --> DSP
  OUT[status: StatusRuns + describe] --> ST
```

The gate, one evaluation per pass of a stage that is ready or waiting:

```mermaid
flowchart TB
  S[stage ready or waiting for approval/lock] --> C{run asked to cancel?}
  C -->|yes| SK[skip stage, release]
  C -->|no| E[environments of the stage's deployment jobs, first-named order]
  E --> L[current checks of each, stored order]
  L --> K{next check}
  K -->|branch_control / required_template fails| F[stage Failed, jobs Skipped + issue]
  K -->|approval: none| A[create approval, wait approval]
  K -->|approval: pending, not due| W1[wait approval]
  K -->|approval: pending, due| X[expire, stage Skipped + warning]
  K -->|approval: rejected| F
  K -->|exclusive_lock: held or older waiter| WL[wait lock on this env; runLatest: cancel older same-pipeline waiters]
  K -->|passes| K
  K -->|no more checks| P[cancel leftover approvals, insert all locks, stage running]
```

Approve or reject:

```mermaid
sequenceDiagram
  participant U as Caller
  participant API as api approve/reject
  participant DB as PostgreSQL
  participant SCH as leader reconcile
  U->>API: POST /api/approvals/512/approve
  API->>DB: approval + run project (404 if unreadable)
  API->>DB: tx: lock run row, lock approval row
  API->>API: 409 closed/expired/canceled run; 403/409 per-kind rules
  API->>DB: insert decision (409 if already decided), update status, audit
  API-->>U: 200 approval with decisions
  SCH->>DB: next tick: gate reads approved, probes lock, inserts lock
```

### Assumptions

- The user's direction to proceed without questions covers this plan's scoping confirmation and its least-code cuts; the cuts are listed under Scope Boundaries with their reasons.
- For a closed approval, the `409` comes before any permission `403`, so every caller sees the same answer (ADR 0018 order).
- `Approval expired` outranks `Succeeded` and `Failed: <stage>` for a completed pull request run that was not canceled (a literal reading of R38; an expiry skips its stage, so such a run often completes `Succeeded`).
- `onTimeout: resume` lets the job go on only when the step's own timeout is shorter than the job's; at the job deadline the approval expires, `onTimeout` applies to the step, and the job still times out. docs/tasks/ManualApproval.md says so.
- Redeploy runs take part in `runLatest` on both sides, like any run of their pipeline; the docs say so.
- A redeploy stopped at the gate also gets the M9 "nothing was deployed" diagnostic; both messages are true, so neither is suppressed.

### Sequencing

```mermaid
flowchart TB
  U1[U1 migration 0007] --> U3[U3 checks routes]
  U2[U2 checks package] --> U3
  U1 --> U4[U4 gate: branch, template, approval]
  U2 --> U4
  U3 --> U4
  U4 --> U5[U5 exclusive lock]
  U4 --> U6[U6 approvals API]
  U4 --> U7[U7 ManualApproval@1]
  U6 --> U7
  U1 --> U8[U8 fork claim rule]
  U4 --> U8
  U5 --> U9[U9 status and timeline]
  U3 --> U10[U10 acceptance]
  U6 --> U10
  U9 --> U10
  U7 --> U10
  U8 --> U10
  U10 --> U11[U11 docs and tech debt]
```

### System-Wide Impact

- **Trust boundary:** the approve and reject routes widen their route gate to `*.read`; every decision rule moves into the handler, so handler tests carry the security proof the matrix test used to carry. The fork rule moves from job start into the claim SQL.
- **Scheduler load:** runs that wait for approval now stay on the 2 s tick (TD-60); each costs one cheap reconcile per tick that writes nothing.
- **Batches and schedules:** a CI run waiting for approval counts as finished for batching and schedules, as a manual stage does today.
- **Git status:** new pending and failure descriptions appear on commits; the outbox already dedups unchanged states.
- **Operators:** migration 0007 is forward only and briefly locks `runs`, `run_stages` and `dispatches` under `lock_timeout`.

### Risks

| Risk | Mitigation |
|---|---|
| A lock row outlives its stage and blocks an environment | `completeStage` and `FinishRun` both release (KTD6); a store test kills a run through `giveUp` and finds no lock rows |
| Two leaders overlap and both take a lock | The `environment_locks` primary key fails the second insert; the reconcile rolls back whole (KTD5) |
| Approve races expiry or cancel | Both sides lock the run row and use the database clock; tests run each race |
| The fork predicate slows every claim | It short-circuits on `fork_environments IS NULL` for all non-fork work |
| A lock-waiting run leaves the tick and stalls the queue | KTD2 keys the run reason on the stage reason; a test asserts the run stays in `TickRunIDs` |

### Sources

- Repo anchors: `checkStage`, `decideStage`, `waitingReason`, `do`, `completeStage` in `internal/server/scheduler/decide.go`; `reconcile`, `finish`, `giveUp`, `counts` in `scheduler/reconcile.go`; `advanceServer`, `stepRecord` in `scheduler/server.go`; `forkEnvironment`, `rc.pool` in `scheduler/jobs.go`; `startDeployment` in `scheduler/deploy.go`; `rc.dispatch` in `scheduler/message.go`; `targetOf`, `QueuedCandidates`, `Claim`, `FailTargetRemoved`, `failWhere` in `internal/server/store/dispatches.go`; `TickRunIDs`, `FinishRun`, `HasUnfinishedCIRun`, `SetRunWaiting` in `store/runs.go`; `ScheduleStateOf` in `store/pipelines.go`; `StartManualStage`, `SetStage`, `stageCols` in `store/stages.go`; `StatusRuns` in `store/outbox.go`; `PoolHasEnvironmentAgent` in `store/environments.go`; `registerTx` in `store/agents.go` (agent upsert before resource rewrite); `table`, `fail`, `audit` in `internal/server/api/server.go`; `pathEnvironment`, `inProject` in `api/environments.go`; `timelineJob` in `api/timeline.go`; `Principal.Can`, `Matrix.Known` in `internal/server/rbac`; `glob` in `internal/server/compiler/match.go`; `describe` in `internal/server/gitprovider/statuses.go`; `TestRedeployAcceptance` in `internal/server/cli/artifacts_e2e_test.go`.
- Flow analysis found the waiting-predicate, `completeStage`, start-stage, batch, `ManualApproval@1` cancel and fork-upgrade gaps that KTD2, KTD3, KTD13, KTD7, KTD9 and KTD10 close.

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Migration 0007 | `migrations/0007_checks.sql` | — |
| U2 | Checks package | `internal/server/checks/`, `internal/server/compiler/match.go` | — |
| U3 | Checks routes | `internal/server/api/environments.go`, `internal/server/store/checks.go` | U1, U2 |
| U4 | Gate: branch, template, approval | `internal/server/scheduler/gate.go`, `scheduler/decide.go`, `internal/server/store/approvals.go`, `store/runs.go`, `store/stages.go` | U1, U2, U3 |
| U5 | Exclusive lock and lockBehavior | `internal/server/store/locks.go`, `scheduler/gate.go` | U4 |
| U6 | Approvals API | `internal/server/api/approvals.go`, `internal/server/rbac/principal.go`, `store/approvals.go` | U4 |
| U7 | ManualApproval@1 | `internal/server/scheduler/server.go`, `internal/server/servertasks/servertasks.go` | U4, U6 |
| U8 | Fork claim rule | `internal/server/store/dispatches.go`, `scheduler/jobs.go`, `scheduler/deploy.go`, `scheduler/message.go` | U1, U4 |
| U9 | Status and timeline | `internal/server/store/outbox.go`, `internal/server/gitprovider/statuses.go`, `scheduler/reconcile.go`, `internal/server/api/timeline.go` | U5 |
| U10 | Acceptance | `internal/server/cli/approvals_e2e_test.go` | U3, U6, U7, U8, U9 |
| U11 | Documentation and tech debt | `docs/` pages, `docs/tech-debt.md` | U10 |

### U1. Migration 0007

- **Goal:** the schema holds checks, approvals, decisions, locks, the new waiting reasons and the fork column.
- **Requirements:** R1, R11, R14, R23, R35, R39; KTD4, KTD5, KTD10.
- **Dependencies:** none.
- **Files:** `migrations/0007_checks.sql`, `internal/server/store/migrate_test.go`.
- **Approach:**
  1. Header, comment style and `SET LOCAL lock_timeout` as in `0006_artifacts.sql`; the `runs`, `run_stages` and `dispatches` statements come last.
  2. Tables and indexes as ADR 0018 "Schema" lists: `environment_checks` (unique by environment and `ordinal`, and by environment and `kind`), `approvals` (kind checks, partial unique index on stage and environment where not canceled, unique on job and step for manual, an index for the inbox), `approval_decisions` (primary key approval and user), `environment_locks` (primary key environment).
  3. Replace the 0004 inline waiting-reason checks (auto-named `runs_waiting_reason_check` and `run_stages_waiting_reason_check`; confirm the names) with wider ones, `NOT VALID` then `VALIDATE`.
  4. `run_stages.waiting_environment_id` referencing `environments`, set exactly when the reason is `approval` or `lock`.
  5. `dispatches.fork_environments bigint[]`, then set it to `'{}'` on queued dispatches of fork runs (KTD10).
  6. No trigger.
- **Patterns to follow:** `migrations/0006_artifacts.sql`; the waiting-reason columns in `migrations/0004_scheduler.sql`.
- **Test scenarios:**
  - The migration applies on an empty database and on one holding M9 rows, and the migration test counts the new file.
  - A queued dispatch of a fork run created before the migration has `fork_environments = '{}'` after it; a non-fork dispatch keeps NULL.
  - A stage row with reason `lock` and no environment is refused; one with reason `manual` and an environment is refused.
- **Verification:** store tests pass on PostgreSQL 16 with the migration applied.

### U2. Checks package

- **Goal:** one pure place decides whether a check list is valid and whether a run passes `branch_control` and `required_template`.
- **Requirements:** R2, R3, R8, R9; KTD11, KTD14; AE11, AE16.
- **Dependencies:** none.
- **Files:** `internal/server/checks/checks.go`, `internal/server/checks/checks_test.go`, `internal/server/compiler/match.go`, `internal/server/compiler/match_test.go`.
- **Approach:**
  1. Export `glob` as `Glob` in `compiler/match.go`, and switch its callers in the package to the new name.
  2. Types per kind, decoded with unknown fields refused; validation returns the normalized list or an error naming the item's index and the rule.
  3. Approval defaults and limits per R2; roles checked through a `known` function the caller passes (`rbac.Matrix.Known`); at least one approver list.
  4. Branch entries normalized to full refs (KTD11).
  5. Branch and template evaluation return pass or a reason that names the environment, the kind and the closest miss (for example the ref a template was pinned to). `required_template` matches only a `templatesUsed` entry with `extends: true`, and compares `refs` against the repository's recorded ref in full form (the `fullRef` rule in `runs/resolver.go`: a name without `refs/` is `refs/heads/<name>`). A recorded ref that is a commit SHA never passes.
- **Patterns to follow:** `compiler/match.go` for matching; the error-joining style of `internal/server/config`.
- **Test scenarios:**
  - Covers AE16. Two `approval` checks are refused; so are an unknown kind, an unknown field, `timeoutMinutes: 43201`, a negative `minApprovals`, and an approval with neither list.
  - An approval with only `approverRoles: [release_manager]` gets `minApprovals` 1, `allowRequester` false and `timeoutMinutes` 1440.
  - An unknown role in `approverRoles` is refused.
  - `allowedBranches: [main]` is stored as `refs/heads/main`.
  - `refs/heads/release/*` passes `refs/heads/release/2026.10`; `refs/heads/main` refuses `refs/tags/main` and `refs/heads/feature/x`; `refs/pull/*/head` passes `refs/pull/7/head`.
  - Covers AE11. A template at `pipelines/dotnet-iis.yml` from repository resource `platform/pipeline-templates` at `refs/tags/v3.2.0` passes `refs: [refs/tags/v*]`; at `refs/heads/main` it fails with a reason naming the ref; a template from `self` fails; a SHA-pinned repository fails; the same template included with `- template:` instead of extended fails; a repository written `ref: v3.2.0` is judged as `refs/heads/v3.2.0` and fails `refs/tags/v*`.
  - A config that is not valid JSON fails evaluation (fail closed).
- **Verification:** package tests pass; no database or network is used.

### U3. Checks routes

- **Goal:** admins read and replace an environment's checks through the API.
- **Requirements:** R1, R2, R4; KTD14; AE16.
- **Dependencies:** U1, U2.
- **Files:** `internal/server/store/checks.go`, `internal/server/store/checks_test.go`, `internal/server/api/environments.go`, `internal/server/api/checks_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`.
- **Approach:**
  1. Store: the checks of one environment in order; a replace that locks the environment row, reads the old list, deletes and inserts in one transaction; and `ChecksOf(project, names)` for the gate (U4), which returns each named environment's id even when it has no checks.
  2. Routes `GET` and `POST /api/environments/{id}/checks` in the table, both `project(...)`, with `pathEnvironment` (`rbac.Read` and `rbac.EnvironmentsManage`).
  3. `POST` validates through U2, resolves each `approverUsers` entry with `store.UserByName` inside the transaction (unknown: `422`), replaces, writes `environment.checks.update` with the old and new lists, and answers `200` with the stored list.
  4. Matrix rows for both routes.
- **Patterns to follow:** `updateResource` in `api/environments.go`; `c.audit` and `s.tx` in `api/server.go`.
- **Test scenarios:**
  - Posting the four reference checks answers `200` with ordinals 1 to 4 and defaults filled; `GET` returns the same list.
  - A second `POST` with two checks replaces the list; the audit row holds both lists.
  - Covers AE16. An `approverUsers` entry `nobody` answers `422` and the stored list is unchanged.
  - A Developer gets `403` on `POST`; a caller who cannot read the project gets `404` on both routes; a non-numeric id gets `404`.
- **Verification:** API and store tests pass; the matrix test covers both routes.

### U4. Gate: branch, template, approval

- **Goal:** a stage starts only after its environments' branch, template and approval checks pass, and it waits for approval without leaving the tick.
- **Requirements:** R3, R6 to R13, R18, R19, R24, R26, R39; KTD1 to KTD4, KTD6, KTD7, KTD13; AE4, AE7, AE10.
- **Dependencies:** U1, U2, U3 (`store.ChecksOf`).
- **Files:** `internal/server/scheduler/gate.go`, `internal/server/scheduler/gate_test.go`, `internal/server/scheduler/decide.go`, `internal/server/scheduler/decide_test.go`, `internal/server/scheduler/wake_test.go`, `internal/server/store/approvals.go`, `internal/server/store/approvals_test.go`, `internal/server/store/stages.go`, `internal/server/store/stages_test.go`, `internal/server/store/jobs.go`, `internal/server/store/runs.go`, `internal/server/store/runs_test.go`, `internal/server/store/pipelines.go`, `internal/server/store/pipelines_test.go`.
- **Approach:**
  1. `store.RunStage` gains `WaitingEnvironmentID`, read by `stageCols` and written by `SetStage`; `StartManualStage` adds `waiting_reason = 'manual'` (KTD13).
  2. `decideStage`, `waitingReason()` and `opWait` per KTD2 and KTD7.
  3. `gate.go`: `rc.gate` per KTD1 and the HTD flowchart, for `branch_control`, `required_template` and `approval`; `exclusive_lock` is left to U5. The `TD-61` shortcut comment goes in U5.
  4. Store approvals: the stage's newest non-canceled approval for an environment, create with snapshot and `expires_at`, expire one (KTD4), and the release helper (KTD6).
  5. `completeStage` gains the instance result (KTD3) and calls the release helper; `FinishRun` calls it for the run. `EndUnfinished` (`store/jobs.go`) also clears `waiting_environment_id`, or `giveUp` breaks the U1 check on a waiting stage.
  6. `TickRunIDs`, `HasUnfinishedCIRun` and `ScheduleStateOf` per KTD7, with the `TD-60` shortcut comment on `TickRunIDs`.
  7. Remove `checkStage`.
- **Execution note:** start with a failing scheduler test for AE4 (a feature branch stops at the gate with Skipped jobs), then the approval waits.
- **Patterns to follow:** `newSim`-style scheduler tests in `scheduler/sim_test.go` and `wake_test.go`; `store.Audit` for the expiry audit row's shape.
- **Test scenarios:**
  - Covers AE4. A run of `refs/heads/feature/x` reaching a stage that deploys to `production` with `branch_control` ends the stage `Failed`, its job instances `Skipped` with an issue naming the branch, the environment and the check, the run `Failed`, and no approval or dispatch rows.
  - A stage with no deployment job, or whose environments have no checks, starts as before.
  - A stage deploying to two environments evaluates the first-named environment's checks first; its second approval is created only after the first is approved.
  - At an approval check the stage waits with reason `approval` and the environment id, one approval exists with the snapshot and `expires_at`, and a second reconcile creates no second approval.
  - With only that stage unfinished the run's waiting reason is `approval`, it stays in `TickRunIDs`, a `run_waiting` event is queued once, and `HasUnfinishedCIRun` counts it as finished.
  - A manual stage started by a user that then waits for approval makes the run `approval`.
  - An approved approval starts the stage; a rejected one fails it with jobs `Skipped`.
  - Covers AE7. A pending approval past `expires_at` becomes `expired` with an `approval.expire` audit row, and the stage and its instances are `Skipped` with the warning "approval expired".
  - Removing the approval check while the stage waits starts the stage and cancels the pending approval (R13).
  - Covers AE10. A run cancel skips the waiting stage and cancels its approval.
  - Editing the check config after the approval exists leaves the approval's snapshot unchanged (R7).
  - A redeploy run is judged on its copied source branch.
  - A stored config that no longer decodes fails the stage.
  - `StartManualStage` on a stage waiting for approval reports conflict.
  - A run that fails through `giveUp` while a stage waits for approval ends, and leaves no pending approval.
  - Leader change: a fresh scheduler reconciling a run whose stage waits for approval keeps it waiting with the same approval, and starts it once the approval is approved.
- **Verification:** scheduler and store tests pass on PostgreSQL 16, with `-race` on `scheduler`.

### U5. Exclusive lock and lockBehavior

- **Goal:** one stage at a time holds a locked environment, and waiters are served by `sequential` or `runLatest`.
- **Requirements:** R14 to R17, R19; KTD5, KTD6, KTD15 (TD-61); AE3, AE8, AE9.
- **Dependencies:** U4.
- **Files:** `internal/server/store/locks.go`, `internal/server/store/locks_test.go`, `internal/server/scheduler/gate.go`, `internal/server/scheduler/gate_test.go`.
- **Approach:**
  1. Store: probe, take-all insert and the `runLatest` cancel statement per KTD5; release is U4's helper.
  2. Gate: an `exclusive_lock` check probes at its position and records the environment; after all checks pass, take every recorded lock or wait on the first unavailable one with reason `lock`.
  3. `lockBehavior` comes from the compiled `Stage.LockBehavior`, which the compiler already resolves.
  4. The `TD-61` shortcut comment where the gate waits on the first unavailable lock.
- **Patterns to follow:** `UnfinishedPullRuns` and the auto-cancel in `runs/create.go` for a cancel without an actor; `RequestRunCancel` for the cancel columns.
- **Test scenarios:**
  - Covers AE3. With the lock free, an approved stage takes the lock and starts; the holder row names its stage and run.
  - Covers AE8. Run 41 waits with reason `lock` while run 40 holds it; when 40's stage completes, the next reconcile of 41 takes the lock.
  - A newer run reconciled first does not take a freed lock while an older run's stage waits for it.
  - A stage whose approval check comes after its lock check holds no lock while it waits for approval (R15).
  - Covers AE9. Under `runLatest`, run 43 starting to wait cancels waiting runs 41 and 42 of the same pipeline with no actor and no audit row; a waiting run of another pipeline and the holder are untouched.
  - A canceled waiter's stage is skipped and the next waiter gets the lock.
  - A run waiting only for a lock keeps a NULL run waiting reason and stays in `TickRunIDs`.
  - Inserting a second holder for the same environment fails with a unique violation.
- **Verification:** store and scheduler tests pass, with `-race` on `scheduler`.

### U6. Approvals API

- **Goal:** people see pending approvals and approve or reject them under the R22 and R28 rules.
- **Requirements:** R20 to R25, R28, R29; KTD8; AE1, AE2, AE5, AE6, AE10, AE17.
- **Dependencies:** U4.
- **Files:** `internal/server/api/approvals.go`, `internal/server/api/approvals_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`, `internal/server/rbac/principal.go`, `internal/server/rbac/rbac_test.go`, `internal/server/store/approvals.go`, `internal/server/store/approvals_test.go`, `internal/server/runs/create.go`.
- **Approach:**
  1. `Principal.RoleIn(project)`.
  2. Store: an approval by id with its run's project, stage, environment or job names; lock it; insert a decision; set its status; list by status for a set of projects (nil: all), newest first, keyed by id like `ListEnvironments`.
  3. Routes `GET /api/approvals`, `POST /api/approvals/{id}/approve` and `…/reject`, all `project(...)` at `rbac.Read`; matrix rows.
  4. The inbox scopes rows to every project for a global role, else `Principal.Projects()`; a bad `status` answers `400`. Items carry R20's fields plus `instructions` and `notifyUsers` from the snapshot.
  5. The decide handler per KTD8; the answer includes the decisions with usernames.
  6. The `TD-59` shortcut comment goes in `runs/create.go` where a trigger-started run is created without a requester.
- **Patterns to follow:** `environments` in `api/environments.go` for project-scoped listing and cursors; `changeRun` and `pathRun` in `api/runs.go`.
- **Test scenarios:**
  - Covers AE1. A Developer approve answers `403`, the approval stays pending, and an `access.denied` row names the route and the reason.
  - Covers AE2. The Release Manager who queued the run answers `409` with "self-approval is not allowed for this environment".
  - Covers AE5. An Admin not in `approverUsers` with only `release_manager` listed answers `403`; listed by username, the same Admin may approve.
  - Covers AE6. With `minApprovals: 2`, one approve leaves it pending; a second user's reject makes it `rejected`.
  - Covers AE10. After a run cancel request, approve answers `409`.
  - Covers AE17. The user who asked for a redeploy cannot approve its approval.
  - A second decision by the same user answers `409`; a past-`expires_at` approval answers `409`; an unreadable project answers `404`; a reject without a comment answers `400`.
  - A successful approve writes one `approval.approve` row with run, stage, environment, decision and comment, in the same transaction as the decision.
  - With `allowRequester: true` the requester may approve; a trigger-started run has no requester (TD-59).
  - Manual kind: a user named in `approvers` without `releases.approve` may approve; an unlisted Developer gets `403`; with `allowApproversToApproveTheirOwnRuns: false` the requester gets `409`, a `releases.approve` holder included.
  - The inbox lists only readable projects' approvals, filters by status, pages newest first, and marks `kind` and `project`.
- **Verification:** API, store and rbac tests pass, with `-race` on `api`.

### U7. ManualApproval@1

- **Goal:** a server job pauses at `ManualApproval@1` until a person decides, the timeout passes, or the run is canceled.
- **Requirements:** R27 to R33; KTD9; AE12, AE13.
- **Dependencies:** U4, U6.
- **Files:** `internal/server/scheduler/server.go`, `internal/server/scheduler/server_test.go`, `internal/server/servertasks/servertasks.go`, `internal/server/servertasks/servertasks_test.go`, `internal/server/store/approvals.go`.
- **Approach:**
  1. `Progress.ApprovalID`; remove the M10 stub case in `servertasks.Step` and its pinning test.
  2. In `advanceServer`, a running `ManualApproval@1` step is handled before the deadline case, per KTD9.
  3. On creation, resolve `approvers` by username; each unknown entry adds a warning issue to the job instance (R28); the snapshot holds the resolved approvers, `allowApproversToApproveTheirOwnRuns`, `onTimeout`, `instructions` and `notifyUsers`.
  4. A run cancel before the step's first look creates no approval.
  5. Inputs per the `ManualApproval@1` assumption: omitted `allowApproversToApproveTheirOwnRuns` is `true` and omitted `onTimeout` is `reject`; boolean and pick-list values compare case-insensitively; a macro value that is not allowed fails the step with a message.
- **Patterns to follow:** the `Wait@1` progress round trip in `advanceServer`; `endServer`.
- **Test scenarios:**
  - Covers AE12. With `approvers: dba.lim`, an approve recorded by `dba.lim` makes the step succeed and the job go on to its next step.
  - A reject fails the step and the job, with the decider and comment in the step message.
  - Covers AE13. With step `timeoutInMinutes: 1` and `onTimeout: resume`, after the deadline the approval is `expired` with an audit row and the step succeeds.
  - With `onTimeout: reject` the expired step fails.
  - With only the job timeout, the approval expires at the deadline and the job ends timed out.
  - A run cancel ends the step `Canceled` and the approval `canceled`, also for a job whose condition is `always()`.
  - `approvers: nobody, dba.lim` adds one warning issue naming `nobody`.
  - A second look at a waiting step writes nothing.
  - With `allowApproversToApproveTheirOwnRuns` omitted the requester may respond; `onTimeout: Resume` resumes; `onTimeout: $(mode)` expanding to `later` fails the step.
- **Verification:** scheduler and servertasks tests pass.

### U8. Fork claim rule

- **Goal:** fork code reaches an environment's agent only through that environment's checks, enforced at claim time.
- **Requirements:** R34 to R36; KTD10, KTD15 (TD-62); AE14, AE15.
- **Dependencies:** U1, U4.
- **Files:** `internal/server/store/dispatches.go`, `internal/server/store/dispatches_test.go`, `internal/server/store/environments.go`, `internal/server/store/environments_test.go`, `internal/server/scheduler/jobs.go`, `internal/server/scheduler/jobs_test.go`, `internal/server/scheduler/deploy.go`, `internal/server/scheduler/deploy_test.go`, `internal/server/scheduler/message.go`, `internal/server/dispatcher/claim_test.go`.
- **Approach:**
  1. `NewDispatch.ForkEnvironments`, inserted by `insertDispatch`.
  2. `rc.dispatch` sets it for fork runs to the ids `ChecksOf` (U3) returns for the stage's deployment environments, or an empty array.
  3. `targetOf` gains the fork predicate per KTD10; reword `FailTargetRemoved`'s message to cover a target removed and an agent barred for a fork run; `TD-62` shortcut comment there.
  4. `PoolHasForkAgent(pool, envIDs)` replaces `PoolHasEnvironmentAgent` in `rc.pool` with the R36 message; delete `forkEnvironment`, the fork branch of `startDeployment` and the `TD-53` shortcut comment.
- **Patterns to follow:** `targetOf`'s existing membership test; `failWhere`.
- **Test scenarios:**
  - Covers AE14. A queued fork job dispatch is offered to `b-01` and not to `web-01` after `web-01` registers into `production`; the claim by `web-01` finds nothing.
  - A non-fork dispatch is claimed as before by an environment's agent.
  - A fork deployment to `staging` is claimable by a `staging` agent that belongs to no other environment, and not by one that also belongs to `production`.
  - A queued fork dispatch pinned to an agent that joins another environment is failed by `FailTargetRemoved` with the reworded message.
  - A fork plain job whose pool has only environment agents fails at start with the R36 message.
  - Covers AE15. In a scheduler test, an authorized fork run's `staging` deployment dispatches, and its `production` stage fails at branch control.
  - A registration that commits while a claim holds the agent row waits, then requeues the running work as before.
- **Verification:** store, scheduler and dispatcher tests pass, with `-race` on `store` and `scheduler`.

### U9. Status and timeline

- **Goal:** the git host and the timeline show approval and lock waits, expiries and check issues.
- **Requirements:** R37, R38, R40; KTD12; AE7, AE8.
- **Dependencies:** U5.
- **Files:** `internal/server/store/outbox.go`, `internal/server/store/outbox_test.go`, `internal/server/gitprovider/statuses.go`, `internal/server/gitprovider/statusworker_test.go`, `internal/server/scheduler/reconcile.go`, `internal/server/scheduler/decide_test.go`, `internal/server/api/timeline.go`, `internal/server/api/timeline_test.go`.
- **Approach:**
  1. `StatusRun` gains the waiting reason and environment name and the expired flag per KTD12.
  2. `describe()` gains the waiting and expired cases in the order KTD12 sets, and the descriptions stay under the 140-character cut.
  3. `snapshot.statusWait()` and the extra recompute condition in `reconcile`.
  4. `timelineJob.Issues` from `RunJob.Issues`, omitted when empty; the stage `WaitingReason` comment lists `manual`, `approval` and `lock`.
  5. Replace the stub expectations in `statusworker_test.go` and `outbox_test.go`.
- **Patterns to follow:** the existing `FailedStage` subquery in `StatusRuns`; the AE17 manual case in `describe`.
- **Test scenarios:**
  - A run whose only work waits for approval on `production` posts pending `Waiting for approval: production`, even before any job started.
  - Covers AE8. A run waiting for a lock posts `Waiting for lock: production`; a run with one stage waiting for approval and another for a lock names the approval.
  - A lock wait that begins while another stage's jobs run posts its text once the last job ends.
  - A stage that moves from approval on `staging` to approval on `production` updates the text.
  - Covers AE7. A completed pull request run with an expired approval posts failure `Approval expired`; a canceled one posts canceled; a non-pull-request run with an expired approval reports its result as usual.
  - The timeline shows a gate-failed stage's job instances with their issue, and a waiting stage's reason.
- **Verification:** store, gitprovider, scheduler and API tests pass.

### U10. Acceptance

- **Goal:** prove the roadmap Accept-when end to end.
- **Requirements:** Success Criteria; F1 to F3; AE1 to AE4.
- **Dependencies:** U3, U6, U7, U8, U9.
- **Files:** `internal/server/cli/approvals_e2e_test.go`.
- **Approach:**
  1. Real server, database and agent as in `TestRedeployAcceptance`; project `shop`, environment `production`, pipeline whose `Deploy_production` stage holds a deployment job to `production` that echoes a line.
  2. Users `dev.tan` (developer), `rm.lee` and `rm.ong` (release managers) in `shop`, created with `store.CreateUser`, given roles through `PATCH /api/users/{id}` with the admin token, each with an API token from `store.CreateToken`; calls as another user reuse the existing `call` helper with that user's token.
  3. Checks posted through the API: `branch_control` on `refs/heads/main` and an approval for `release_manager`.
  4. Runs are queued manually through `POST /api/projects/shop/pipelines/{id}/runs`, because a trigger-started run has no requester (TD-59).
- **Patterns to follow:** `TestRedeployAcceptance`, `waitFor`, `startAgent`, `gitE2E.call`.
- **Test scenarios:**
  - `rm.lee` queues a run of `main`; the inbox shows one pending approval and the run's `waitingReason` is `approval`.
  - Covers AE1. `dev.tan` approves and gets `403`.
  - Covers AE2. `rm.lee` approves and gets `409` with the self-approval message.
  - Covers AE3. `rm.ong` approves and gets `200`; the deployment job runs on the agent and the run succeeds.
  - Covers AE4. The admin queues a run of `refs/heads/feature/x`; the run fails, the timeline shows the branch-control issue on the stage's job, and the inbox holds no approval for that run.
- **Verification:** the acceptance passes with `pipelines-testdb` running.

### U11. Documentation and tech debt

- **Goal:** the docs describe what M10 built and close the open items it settled.
- **Requirements:** R41; KTD15.
- **Dependencies:** U10.
- **Files:** `docs/environments-and-approvals.md`, `docs/api/rest.md`, `docs/rbac.md`, `docs/security.md`, `docs/git-hosts.md`, `docs/yaml-reference.md`, `docs/tasks/ManualApproval.md`, `docs/tasks/README.md`, `docs/runbooks/approve-production-release.md`, `docs/architecture.md`, `docs/roadmap.md`, `docs/tech-debt.md`, `docs/adr/0018-environment-checks-approvals-and-locks.md`, `docs/deployment-strategies.md`, `docs/artifacts-and-redeploy.md`, `README.md`.
- **Approach:**
  1. environments-and-approvals.md: replace `waiting_approval` with stage status `waiting` and reason `approval` (pseudo-code, table, state diagram); replace the `INSERT ... ON CONFLICT DO NOTHING` lock description with the holder row and stage waiters; address the checks example by numeric id; close each open item this plan settles (order, replace, defaults, usernames, cancel, requester as TD-59).
  2. rest.md: checks routes live; approvals routes with `kind`, `project`, `instructions`, `notifyUsers`, the error order and the decisions in the answer; stage and run `waitingReason` values; job instance `issues` in the timeline; the environment list's `checks` count moves to M14; close the checks-route TBD.
  3. rbac.md: approve and reject gated at `*.read` with the handler rules; `RoleIn` wording for "effective role".
  4. ManualApproval.md: implemented status; the requester rule includes `releases.approve` holders; a comment is required to reject; unknown approvers become a warning issue; `resume` and the job deadline.
  5. security.md and git-hosts.md: fork rule at claim time; the three status descriptions are produced. security.md fork rule 3, the fork threat row and the "Forks are sealed off" bullet say that an authorized fork run deploys, with its own artifacts, to any environment whose checks pass, including one with no checks. A checklist line says to give every environment that must not take fork code a `branch_control` check, and to keep an environment's agents in a pool only its deployments use, because a plain job on that pool runs without the environment's checks.
  6. ADR 0018: status implemented, the fork pinned-dispatch line now names the shared, reworded target-removed message, and the `GET /api/environments` `checks` count line moves to M14 (R5).
  7. tech-debt.md: TD-53 resolved; TD-59 to TD-62 added; the M10 row of the milestone table.
  8. approve-production-release.md: a lock wait ends when the holding run's stage finishes or its run is canceled; a holder whose job waits in the queue (TD-48) keeps the lock until its run is canceled, so cancel the run that holds the stage.
  9. roadmap.md, architecture.md, README: M10 done; the `checks` package row reads "every replica (validation), leader (evaluation)".
- **Test expectation:** none -- documentation; the brand-word lint and the link checks in `make lint` cover it.
- **Verification:** no "TBD" this plan settles and no "milestone M10" future tense remains in the docs; `make lint` passes.

---

## Verification Contract

| Gate | Command (through `MSYS_NO_PATHCONV=1 scripts/dev.sh …`) | Applies to |
|---|---|---|
| Format | `gofmt -l .` prints nothing | all units |
| Modules | `go mod tidy -diff` prints nothing (no new dependency) | all units |
| Vet | `go vet ./...` and `GOOS=windows go vet ./...` | all units |
| Lint | `make lint` (staticcheck, brand words, license and NOTICE, links) | all units |
| Tests | `go test ./...` with `pipelines-testdb` and `pipelines-tests3` running (`CI_REQUIRE_DB=1`, `CI_REQUIRE_S3=1`) | all units |
| Race | `go test -race` on `internal/server/api`, `store`, `scheduler`, `dispatcher` | U3 to U9 |
| Acceptance | `TestApprovalAcceptance` (U10) | U10 |

---

## Definition of Done

- Every unit's test scenarios exist and pass, and every gate above is green.
- The roadmap Accept-when holds through U10: a Developer's approve gets `403`, self-approval is refused, a Release Manager's approve releases the stage, and a feature branch is blocked by branch control.
- `checkStage`, the M7 fork stopgaps, `PoolHasEnvironmentAgent` and the `ManualApproval@1` stub are gone, and TD-53 is resolved.
- Each shortcut has a `// shortcut: … (TD-nn)` comment and a `docs/tech-debt.md` row (TD-59 to TD-62).
- No dead or experimental code from abandoned approaches remains in the diff.
- `ce-simplify-code` and `ce-code-review` ran and their accepted findings are applied; then M10 is committed and pushed to `origin main`.
