# Wait@1

> Status: implemented in milestone M7, in `pool: server` jobs.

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

1. The scheduler runs the task in the server when the `pool: server` job reaches the step.
   No agent is used.
2. `delayForMinutes` must be a whole number from `0` to `86400`. Any other value fails the step
   with `delayForMinutes '<value>' must be a whole number of minutes from 0 to 86400`. A
   `$(var)` macro in the value is expanded with the job's variables first. A macro that names no
   variable stays as written, so it fails the step.
3. With `delayForMinutes: 0`, the task succeeds at once.
4. Otherwise the step waits `delayForMinutes` minutes from when it starts, on the database clock,
   then succeeds. The scheduler looks at the step every 2 seconds, so the wait may run up to a
   few seconds long.
5. The job's `timeoutInMinutes` still applies: it defaults to 60, and `0` means 43200 (30 days),
   the most a server job may wait. Set it at least one minute longer than the wait, or the job
   fails first with `TimedOut`.
6. Canceling the run ends the wait at once, and the job ends `Canceled`, unless the job's
   condition still holds under `canceled()`.

## Examples

Wait five minutes after a manual confirmation (`ManualApproval@1` runs since M10):

```yaml
jobs:
  - job: Approve
    pool: server
    steps:
      - task: ManualApproval@1
        inputs:
          notifyUsers: dba-team
          approvers: dba.lim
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
