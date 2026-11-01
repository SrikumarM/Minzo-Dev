# ManualApproval@1

> Status: implemented in milestone M10 ([ADR 0018](../adr/0018-environment-checks-approvals-and-locks.md)).
> The request appears in `GET /api/approvals` and is answered through the approvals API
> ([../api/rest.md](../api/rest.md#approvals)); the SPA inbox arrives with the web UI (M14).

> Tier: T1. Implemented in v1.

## Purpose

Pauses a server job until a person approves or rejects it, for up to 30 days. Use it for a
human check inside a pipeline, such as confirming a maintenance window.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Pool | `pool: server` only. |
| Who may respond | Users who hold the `approvals.decide` permission, or who are listed in `approvers`. |

This task is not a release gate. Anyone who can edit the YAML can remove it. Production gates
belong on the environment as an approval check, which YAML cannot change. See
[../environments-and-approvals.md](../environments-and-approvals.md).

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `notifyUsers` | — | string | — | — | Yes. An empty string `''` is allowed. | Users or groups to tell that the run is waiting, comma-separated or one per line. Shown on the approval as given; nothing is sent to them yet ([TD-245](../tech-debt.md#register)). |
| `approvers` | — | string | — | — | No | Usernames who may respond, comma-separated. Holders of `approvals.decide` in the run's project may always respond. An entry that names no user, a group or a role included, is ignored with a warning on the job. |
| `allowApproversToApproveTheirOwnRuns` | — | boolean | `true` | — | No | Let the user who queued the run respond to it. `false` refuses that user, holders of `approvals.decide` included. |
| `instructions` | — | multiLine | — | — | No | Text shown to the person who responds. |
| `onTimeout` | — | pickList | `reject` | `reject`, `resume` | No | Result when nobody responds in time: `reject` fails the task, `resume` lets the job go on. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job. It
   creates a pending approval of kind `manual`, which names the job instead of an environment.
2. The job waits. The request is listed by `GET /api/approvals` with its `instructions` and
   `notifyUsers`. A project channel subscribed to `approval.waiting` is told ([ADR 0036](../adr/0036-notifications.md)); the users in `notifyUsers` are not yet ([TD-245](../tech-debt.md#register)).
3. A user who holds `approvals.decide` in the run's project, or is listed in `approvers`,
   answers with `POST /api/approvals/{id}/approve` or `…/reject`. Anyone else gets `403`. One
   answer decides:
   - Approve: the task succeeds and the job goes on to its next step.
   - Reject: the task fails with `approval <id> was rejected by <user>: <comment>`, and the job
     fails. A reject needs a comment (`400` without one).
4. The user who queued the run, or asked for the redeploy, may respond only when
   `allowApproversToApproveTheirOwnRuns` is `true`; otherwise they get `409`, even when they hold
   `approvals.decide`. A run started by a trigger has no requester, so this rule refuses nobody
   for it (TD-59 in [../tech-debt.md](../tech-debt.md)).
5. The step's `timeoutInMinutes`, capped by the job's deadline, limits the wait; the approval's
   `expiresAt` shows it. The wait never exceeds 30 days. When the time runs out, the approval
   becomes `expired`:
   - `onTimeout: reject`: the task fails with `approval <id> expired: nobody responded in time`.
   - `onTimeout: resume`: the task succeeds and the job goes on.
   When the wait ends at the job's deadline, `onTimeout` sets the step's result, and then the
   job times out as usual. Give the step a shorter `timeoutInMinutes` for `resume` to go on.
6. A server job's `timeoutInMinutes` defaults to 60 and is at most 43200 (30 days); `0` means
   43200 ([../yaml-reference.md](../yaml-reference.md#server-jobs)).
7. Canceling the run ends the wait, whatever the job's condition: the task ends `Canceled` and
   the approval `canceled`.
8. Every response is written to the audit log as `approval.approve` or `approval.reject`, and
   every refused one as `access.denied`.
9. The scheduler looks at the waiting step on its 2 s tick, so a response takes effect within
   about 2 s.

## Examples

Confirm a maintenance window, then wait five minutes:

```yaml
stages:
  - stage: Confirm
    jobs:
      - job: Approve
        pool: server
        timeoutInMinutes: 120
        steps:
          - task: ManualApproval@1
            inputs:
              notifyUsers: dba-team
              approvers: dba.lim, dba.wong
              allowApproversToApproveTheirOwnRuns: false
              instructions: Confirm the maintenance window before index rebuild.
              onTimeout: reject
          - task: Wait@1
            inputs: { delayForMinutes: 5 }
```

An optional pause that goes on by itself after a day:

```yaml
jobs:
  - job: SmokeReview
    pool: server
    timeoutInMinutes: 1500
    steps:
      - task: ManualApproval@1
        timeoutInMinutes: 1440
        inputs:
          notifyUsers: qa-leads
          instructions: |
            Check the staging smoke-test dashboard.
            Reject to stop the rollout. With no answer in 24 hours, the rollout continues.
          onTimeout: resume
```

## Migrating

See [task-map](../migration/task-map.md).
