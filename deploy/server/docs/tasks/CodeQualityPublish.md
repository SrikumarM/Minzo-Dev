# CodeQualityPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Waits for the SonarQube server to finish processing this job's analyses, then shows the
quality gate result on the run.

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
2. The task finds the analyses that this job uploaded. When there are none, the task fails.
3. It polls the server until each analysis is processed. Processing that takes longer than
   `pollingTimeoutSec` seconds fails the task.
4. It adds the quality gate status of each analysis to the run's summary and as a run
   property.
5. A failed quality gate is shown on the run, but it does not fail the step. To stop the run
   on a failed gate, check the status in a later `script` step.

## Examples

Publish the gate result with a longer wait:

```yaml
steps:
  - task: CodeQualityPublish@1
    inputs:
      pollingTimeoutSec: '600'
```

## Migrating

See [task-map](../migration/task-map.md).
