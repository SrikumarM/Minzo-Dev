# CodeQualityPublish@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Waits for the SonarQube server to finish processing this job's analyses, then logs each
quality gate result and sets `CodeQuality.QualityGateStatus`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A `CodeQualityPrepare@1` step and at least one analysis earlier in the same job. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `pollingTimeoutSec` | — | string | `300` | — | Yes | Longest wait for the server to finish processing, in seconds. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds the analyses that this job uploaded: the `report-task.txt` file each
   analysis after a `CodeQualityPrepare@1` step wrote. When there are none, the task fails.
3. It polls the server (`GET /api/ce/task`, every 2 seconds) until each analysis is processed,
   with the credentials of the `CodeQualityPrepare@1` connection, sent only to that
   connection's server. Processing that takes longer than `pollingTimeoutSec` seconds in all
   fails the task, and so does processing that ends `FAILED` or `CANCELED`.
4. It reads the quality gate of each analysis (`GET /api/qualitygates/project_status`) and
   logs its status, the project's dashboard link and each gate condition. The run page has no
   summary section or run properties yet, so the log replaces them
   ([TD-197](../tech-debt.md#register)). The variable `CodeQuality.QualityGateStatus` holds
   the worst status of the job's analyses (`ERROR`, `WARN`, `OK` or `NONE`) for later steps.
5. A failed quality gate (`ERROR`) adds a warning and ends the step Succeeded with issues, but
   it does not fail the step. To stop the run on a failed gate, check
   `$(CodeQuality.QualityGateStatus)` in a later `script` step.
6. `pollingTimeoutSec` that is not a whole number of seconds above 0 fails the task.

## Examples

Publish the gate result with a longer wait, then stop the run on a failed gate:

```yaml
steps:
  - task: CodeQualityPublish@1
    inputs:
      pollingTimeoutSec: '600'
  - script: test "$(CodeQuality.QualityGateStatus)" != ERROR
```

## Migrating

See [task-map](../migration/task-map.md).
