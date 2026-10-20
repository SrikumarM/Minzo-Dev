# ManualValidation@1

> Status: design specification (Phase A). Not implemented yet.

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

`—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `notifyUsers` | string | TBD | — | No | Who is told that the run is waiting. List format: TBD. |
| `approvers` | string | TBD | — | No | Who may respond, in addition to holders of `releases.approve`. Whether entries are users, roles or groups, and the list format: TBD. |
| `instructions` | multiLine | TBD | — | No | Text shown to the person who responds. |
| `onTimeout` | pickList | `reject` | `reject`, `resume` | No | What happens when nobody responds in time. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job.
2. The job waits. The users in `notifyUsers` see the request in the platform's inbox. Email
   and webhook notification are later add-ons.
3. A user who holds `releases.approve` or is listed in `approvers` responds:
   - Approve: the task succeeds and the job goes on to its next step.
   - Reject: the task fails, and the job fails.
4. Whether the person who queued the run may respond, and whether a comment is required: TBD.
5. The job's `timeoutInMinutes` limits the wait. The wait never exceeds 30 days. When the
   time runs out:
   - `onTimeout: reject`: the task fails.
   - `onTimeout: resume`: the task succeeds and the job goes on.
6. How `timeoutInMinutes: 0` maps to a limit for server jobs: TBD.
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
          - task: ManualValidation@1
            inputs:
              approvers: dba-team
              instructions: Confirm the maintenance window before index rebuild.
              onTimeout: reject
          - task: Delay@1
            inputs: { delayForMinutes: 5 }
```

An optional pause that goes on by itself after a day:

```yaml
jobs:
  - job: SmokeReview
    pool: server
    timeoutInMinutes: 1440
    steps:
      - task: ManualValidation@1
        inputs:
          notifyUsers: qa-leads
          instructions: |
            Check the staging smoke-test dashboard.
            Reject to stop the rollout. With no answer in 24 hours, the rollout continues.
          onTimeout: resume
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
