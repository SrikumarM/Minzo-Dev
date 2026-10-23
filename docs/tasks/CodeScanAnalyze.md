# CodeScanAnalyze@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> Needs the platform's **code-scanning store**, which is backlog.

## Purpose

Finishes the CodeQL database that `CodeScanInit@1` started, runs the chosen queries, and sends
the SARIF results to the code-scanning store.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A `CodeScanInit@1` step earlier in the same job. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `WaitForProcessing` | — | boolean | `false` | `true`, `false` | No | Wait until the code-scanning store has processed the results before the step ends. |
| `WaitForProcessingInterval` | — | string | `5` | — | No. Shown when `WaitForProcessing` = `true`. | Seconds between status checks while waiting. |
| `WaitForProcessingTimeout` | — | string | `120` | — | No. Shown when `WaitForProcessing` = `true`. | Longest wait for processing, in seconds. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task reads the database location that `CodeScanInit@1` saved. When there is none, the
   task fails.
3. It finalizes the database and runs the query suite chosen at init time.
4. It uploads the SARIF file to the code-scanning store for this repository and commit.
5. With `WaitForProcessing: true`, it asks the store for the status every
   `WaitForProcessingInterval` seconds. It fails when processing fails or does not finish
   within `WaitForProcessingTimeout` seconds.
6. A CodeQL command that exits with a non-zero code, or an upload error, fails the task.

## Examples

Analyze and wait for the results to be processed:

```yaml
steps:
  - task: CodeScanInit@1
    inputs:
      languages: csharp
      querysuite: security-and-quality
  - task: DotNetCli@1
    inputs:
      command: build
      projects: src/**/*.csproj
  - task: CodeScanAnalyze@1
    inputs:
      WaitForProcessing: true
      WaitForProcessingInterval: 10
      WaitForProcessingTimeout: 300
```

## Migrating

See [task-map](../migration/task-map.md).
