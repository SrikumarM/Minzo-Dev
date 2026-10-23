# CoveragePublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Collects code coverage reports from the test steps of a job, merges them, and publishes the
result to the run. The run then shows a coverage summary and an HTML report.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `summaryFileLocation` | — | string | — | A path or minimatch pattern | Yes | Coverage summary files with line, method and class counts, for example `$(System.DefaultWorkingDirectory)/app/**/coverage.cobertura.xml`. All matches are merged into one report. |
| `pathToSources` | — | filePath | — | An absolute folder path | No | Root of the source files, for reports that store relative paths, such as JaCoCo. Also useful when the tests ran in a container whose paths differ from the agent's. |
| `failIfCoverageEmpty` | — | boolean | `false` | `true`, `false` | No | Fail the task when there is no coverage data to publish. |

## Outputs

None.

## Behaviour

1. Match `summaryFileLocation`. No match:
   - `failIfCoverageEmpty: true`: the task fails.
   - Otherwise, the task logs a warning and succeeds.
2. Read each report. Supported formats: Cobertura and JaCoCo XML. More formats, such as LCOV:
   TBD.
3. Resolve source paths against `pathToSources` when the reports hold relative paths.
4. Merge all reports into one summary and one HTML report.
5. Publish the summary to the run, and the HTML report as a file of the run. Where the run
   stores them and how the UI shows them: TBD.
6. Running the task more than once in a run: TBD (merge or replace).

## Examples

Publish Cobertura coverage from a .NET test step:

```yaml
steps:
  - script: dotnet test --collect "XPlat Code Coverage"
  - task: CoveragePublish@1
    inputs:
      summaryFileLocation: $(Agent.TempDirectory)/**/coverage.cobertura.xml
      failIfCoverageEmpty: true
```

Publish JaCoCo coverage for a Java module:

```yaml
steps:
  - task: CoveragePublish@1
    inputs:
      summaryFileLocation: $(System.DefaultWorkingDirectory)/orders/target/site/jacoco/jacoco.xml
      pathToSources: $(System.DefaultWorkingDirectory)/orders/src/main/java
```

## Migrating

See [task-map](../migration/task-map.md).
