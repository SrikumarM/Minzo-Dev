# ManualApproval@1

> Status: design specification. The task runs in `pool: server` from milestone M10, which adds the
> approvals inbox and its response API. Until then a server job that reaches it fails the step
> with `ManualApproval@1 runs in pool: server from milestone M10`.

> Tier: T1. Implemented in v1.

## Purpose

Pauses a server job until a person approves or rejects it, for up to 30 days. Use it for a
human check inside a pipeline, such as confirming a maintenance window.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Pool | `pool: server` only. |
| Who may respond | Users who hold the `releases.approve` permission, or who are listed in `approvers`. |

This task is not a release gate. Anyone who can edit the YAML can remove it. Production gates
belong on the environment as an approval check, which YAML cannot change. See
[../environments-and-approvals.md](../environments-and-approvals.md).

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `notifyUsers` | — | string | — | — | Yes. An empty string `''` is allowed. | Users or groups to tell that the run is waiting, comma-separated or one per line. |
| `approvers` | — | string | — | — | No | Users or groups who may respond, comma-separated. Holders of `releases.approve` may always respond. Whether roles may be listed: TBD. |
| `allowApproversToApproveTheirOwnRuns` | — | boolean | `true` | — | No | Let a listed approver respond to a run they queued themselves. |
| `instructions` | — | multiLine | — | — | No | Text shown to the person who responds. |
| `onTimeout` | — | pickList | `reject` | `reject`, `resume` | No | Result when nobody responds in time: `reject` fails the task, `resume` lets the job go on. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job.
2. The job waits. The users in `notifyUsers` see the request in the platform's inbox. Email
   and webhook notification are later add-ons. With `notifyUsers: ''`, nobody is told.
3. A user who holds `releases.approve` or is listed in `approvers` responds:
   - Approve: the task succeeds and the job goes on to its next step.
   - Reject: the task fails, and the job fails.
4. The user who queued the run may respond only when `allowApproversToApproveTheirOwnRuns`
   is `true`. Whether this also limits holders of `releases.approve`: TBD. Whether a comment is
   required: TBD.
5. The step's or the job's `timeoutInMinutes` limits the wait. The wait never exceeds 30 days.
   When the time runs out:
   - `onTimeout: reject`: the task fails.
   - `onTimeout: resume`: the task succeeds and the job goes on.
6. A server job's `timeoutInMinutes` defaults to 60 and is at most 43200 (30 days); `0` means
   43200 ([../yaml-reference.md](../yaml-reference.md#server-jobs)).
7. Canceling the run ends the wait, and the task is canceled.
8. Every response is written to the audit log.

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
              approvers: dba-team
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
