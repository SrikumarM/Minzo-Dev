# CodeQualityAnalyze@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs the SonarQube scanner set up by `CodeQualityPrepare@1` and uploads the analysis to the
server. For .NET builds it runs the scanner's `end` step after the build.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A `CodeQualityPrepare@1` step earlier in the same job, with `scannerMode` `dotnet` or `cli`. A JDK for the scanner. With `dotnet`, `dotnet` on the step's `PATH`. |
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
2. The task reads the settings that the last `CodeQualityPrepare@1` of the job stored. When
   there are none, the task fails. After `scannerMode: other` there is nothing to run, and the
   task fails: the Maven or Gradle step runs that analysis.
3. It picks the Java from `jdkversion`: the variable or agent environment variable it names,
   else `JAVA_HOME`. With neither, the standalone scanner runs the `java` on the step's `PATH`.
   With `cli`, no usable Java fails the task. The scanner gets the Java as `JAVA_HOME`.
4. It runs the scanner, with the settings in the environment variable
   `SONARQUBE_SCANNER_PARAMS` and the token in `SONAR_TOKEN`, never on the command line: the
   .NET scanner's `end` step for `dotnet`, in the folder where `begin` ran, or the standalone
   scanner for `cli`, in `System.DefaultWorkingDirectory`. The task starts the standalone
   scanner's Java itself, as the scanner's start script does, with the options in the
   environment variable `SONAR_SCANNER_OPTS` when it is set.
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
