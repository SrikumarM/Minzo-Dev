# WorkItemQueryGate@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Svc. Needs a platform service that does not exist yet; backlog.
>
> Needs a **work-item tracker**: a platform service that stores work items and saved queries.
> The platform has none yet; backlog.

## Purpose

Runs a saved work-item query from a server job and checks the number of items it returns. The
step passes when the count lies between the lower and the upper threshold. Use it, for example,
to block a release while open blocking bugs exist.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Automatic demands | None. |
| Pool | `pool: server` only. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `queryId` | — | string | — | A saved query of the current project | Yes | Query to run. It can be a built-in or a custom query. |
| `maxThreshold` | — | string | `0` | A whole number, `0` or more | Yes | Largest item count that still passes. |
| `minThreshold` | — | string | `0` | A whole number, `0` or more | Yes | Smallest item count that still passes. |

## Outputs

None.

## Behaviour

1. Until a work-item tracker exists, the compiler rejects the task with an error that names the
   missing service.
2. Once it exists:
   - The scheduler runs the task in the server when it reaches the `pool: server` job.
   - The server runs `queryId` in the current project and counts the items.
   - The task succeeds when `minThreshold` <= count <= `maxThreshold`. Otherwise it fails and
     logs the count.
   - With both thresholds at `0`, the task passes only when the query returns no item.

## Examples

Block the release while any blocking bug is open:

```yaml
jobs:
  - job: BugGate
    pool: server
    steps:
      - task: WorkItemQueryGate@1
        inputs:
          queryId: open-blocking-bugs
          maxThreshold: '0'
```

## Migrating

See [task-map](../migration/task-map.md).
