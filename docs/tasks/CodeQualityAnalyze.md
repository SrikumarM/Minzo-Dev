# CodeQualityAnalyze@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Runs the SonarQube scanner set up by `CodeQualityPrepare@1` and uploads the analysis to the
server. For .NET builds it runs the scanner's `end` step after the build.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A `CodeQualityPrepare@1` step earlier in the same job, with `scannerMode` `dotnet` or `cli`. A JDK for the scanner. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `jdkversion` | — | pickList | `JAVA_HOME_17_X64` | `JAVA_HOME`, `JAVA_HOME_17_X64`, `JAVA_HOME_21_X64` | Yes | Java the scanner runs on. `JAVA_HOME` uses that variable. The other values use the matching `JAVA_HOME_<version>_X64` variable, and fall back to `JAVA_HOME` when it is not set. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task reads the settings that `CodeQualityPrepare@1` stored. When there are none, the
   task fails.
3. It picks the Java from `jdkversion`. No usable Java fails the task.
4. It runs the scanner: the `end` step for `dotnet`, or the standalone scanner for `cli`.
5. The scanner uploads the report to the server. A non-zero exit code fails the task.

## Examples

Run the analysis on a set Java:

```yaml
steps:
  - task: CodeQualityAnalyze@1
    inputs:
      jdkversion: JAVA_HOME_21_X64
```

## Migrating

See [task-map](../migration/task-map.md).
