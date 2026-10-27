# CodeScanPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> Needs the platform's **code-scanning store**, which is backlog.

## Purpose

Collects SARIF files written by any code-scanning tool, merges them into one file, adds run
and repository data, and sends the result to the code-scanning store.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | None beyond the agent |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SarifsInputDirectory` | — | multiLine | — | — | No | Folders that hold the SARIF files, one per line. When it is empty, the task looks in a fixed set of default locations. |
| `EnableRecursiveScanning` | — | boolean | `false` | `true`, `false` | No | Also search the subfolders of each folder. |
| `Category` | — | string | — | — | No | Label that groups these results apart from other scans. Use it for tools other than CodeQL. It is ignored for CodeQL results. |
| `WaitForProcessing` | — | boolean | `false` | `true`, `false` | No | Wait until the code-scanning store has processed the results before the step ends. |
| `WaitForProcessingInterval` | — | string | `5` | — | No. Shown when `WaitForProcessing` = `true`. | Seconds between status checks while waiting. |
| `WaitForProcessingTimeout` | — | string | `120` | — | No. Shown when `WaitForProcessing` = `true`. | Longest wait for processing, in seconds. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds `*.sarif` files in `SarifsInputDirectory`, searching subfolders when
   `EnableRecursiveScanning: true`. No file found fails the task.
3. It merges the files into one SARIF file and adds the repository, commit, run and
   `Category`.
4. It uploads the file to the code-scanning store.
5. With `WaitForProcessing: true`, it checks the status every `WaitForProcessingInterval`
   seconds. It fails when processing fails or does not finish within
   `WaitForProcessingTimeout` seconds.
6. An invalid SARIF file or an upload error fails the task.

## Examples

Publish the results of a third-party scanner:

```yaml
steps:
  - script: ./tools/run-scanner.sh --format sarif --output $(Build.ArtifactStagingDirectory)/sarif
    displayName: Run scanner
  - task: CodeScanPublish@1
    inputs:
      SarifsInputDirectory: $(Build.ArtifactStagingDirectory)/sarif
      Category: dependency-lint
```

## Migrating

See [task-map](../migration/task-map.md).
