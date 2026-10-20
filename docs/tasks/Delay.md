# Delay@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Pauses a server job for a set number of minutes without holding an agent. Use it, for example,
to let a change settle before the next stage.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Pool | `pool: server` only. |

## Inputs

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `delayForMinutes` | int | `0` | `0` to `86400` | No | Minutes to wait. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job.
2. With `delayForMinutes: 0`, the task succeeds at once.
3. Otherwise the job waits for `delayForMinutes` minutes, then the task succeeds.
4. The job's `timeoutInMinutes` still applies. A wait longer than the job timeout ends with
   the job timing out. How `timeoutInMinutes: 0` maps to a limit for server jobs: TBD.
5. Canceling the run ends the wait, and the task is canceled.

## Examples

Wait five minutes after a manual confirmation:

```yaml
jobs:
  - job: Approve
    pool: server
    steps:
      - task: ManualValidation@1
        inputs:
          approvers: dba-team
          instructions: Confirm the maintenance window.
      - task: Delay@1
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
          - task: Delay@1
            inputs:
              delayForMinutes: 30
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
