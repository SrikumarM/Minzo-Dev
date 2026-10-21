# Wait@1

> Status: design specification (Phase A). Not implemented yet.

> Tier: T1. Implemented in v1.

## Purpose

Pauses a server job for a set number of minutes without holding an agent. Use it, for example,
to let a change settle before the next stage.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Pool | `pool: server` only. |

## Inputs

`—` in the Aliases column means none.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `delayForMinutes` | — | string | `0` | Whole minutes, `0` to `86400` (60 days) | Yes | How long to pause. `0` continues at once. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job.
2. With `delayForMinutes: 0`, the task succeeds at once.
3. Otherwise the job waits for `delayForMinutes` minutes, then the task succeeds.
4. The job's `timeoutInMinutes` still applies. Set it at least one minute longer than the
   wait, or the job times out first and fails. How `timeoutInMinutes: 0` maps to a limit for
   server jobs: TBD.
5. Canceling the run ends the wait, and the task is canceled.

## Examples

Wait five minutes after a manual confirmation:

```yaml
jobs:
  - job: Approve
    pool: server
    steps:
      - task: ManualApproval@1
        inputs:
          approvers: dba-team
          instructions: Confirm the maintenance window.
      - task: Wait@1
        inputs: { delayForMinutes: 5 }
```

Let staging soak for half an hour before production:

```yaml
stages:
  - stage: Soak
    dependsOn: Deploy_staging
    jobs:
      - job: Wait
        pool: server
        timeoutInMinutes: 45
        steps:
          - task: Wait@1
            inputs:
              delayForMinutes: '30'
```

## Migrating

See [task-map](../migration/task-map.md).
