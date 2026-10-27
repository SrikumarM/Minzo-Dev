# ManualPause@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. In the backlog.

## Purpose

Pauses a server job so that someone can do a manual step, then resume or reject the run. It
differs from `ManualApproval@1` in that it has no approver list: anyone with the
`approvals.decide` permission may respond.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Pool | `pool: server` only. |
| Who may respond | Users who hold the `approvals.decide` permission. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `instructions` | — | multiLine | — | — | No | Text shown to the person who resumes or rejects the run. Variables are expanded. |
| `emailRecipients` | — | string | — | — | No | Users or groups to tell that the run is paused. List format: TBD. |
| `onTimeout` | — | pickList | `reject` | `reject`, `resume` | No | Result when nobody responds before the timeout: `reject` fails the task, `resume` lets the job go on. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job.
2. The job waits. The users in `emailRecipients` see the request in the platform's inbox.
3. A user who holds `approvals.decide` responds:
   - Resume: the task succeeds and the job goes on.
   - Reject: the task fails, and the job fails.
4. The step's or the job's `timeoutInMinutes` limits the wait. The longest wait: TBD (30 days,
   as for `ManualApproval@1`, is assumed). When the time runs out, `onTimeout` decides.
5. Canceling the run ends the wait, and the task is canceled. Every response is audited.

## Examples

```yaml
jobs:
  - job: SwapDns
    pool: server
    timeoutInMinutes: 240
    steps:
      - task: ManualPause@1
        inputs:
          instructions: Switch the DNS record for $(Build.BuildNumber), then resume.
          emailRecipients: network-team
          onTimeout: reject
```

## Migrating

See [task-map](../migration/task-map.md).
