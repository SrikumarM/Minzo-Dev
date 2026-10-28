# CoveragePublish@1

> Status: implemented after v1, in the fifth Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Collects code coverage reports from the test steps of a job, sums them, and publishes the
result to the run. The run's **Tests** tab then shows the line and branch coverage, and the
reports are kept as an artifact of the run.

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
   `summaryFileLocation` is matched under `$(System.DefaultWorkingDirectory)` when it is
   relative.
2. Read each report. Supported formats: Cobertura XML (the `lines-covered`, `lines-valid`,
   `branches-covered` and `branches-valid` counts of its root) and JaCoCo XML (the report-level
   `LINE` and `BRANCH` counters). Other formats, such as LCOV, are not read: a report that is
   not Cobertura or JaCoCo is left out with a warning.
3. `pathToSources` is accepted and not read: the summary needs no source files, and no HTML
   report is built.
4. Sum the counts of all reports into one summary. Reports are summed, not merged by source
   file, so a file that two reports cover counts twice, and no HTML report is built
   ([TD-159](../tech-debt.md#register)). No lines and no branches counted is "no coverage data".
5. Publish the matched reports as an artifact of the run named
   `Coverage_<dispatch>_<step>_<random>`, then send the summary to the server's test-results
   store. The run page's **Tests** tab shows it per job, with the artifact's name
   ([web-ui.md](../web-ui.md#tests)). A failed upload or send fails the task.
6. Running the task more than once in a run: each step's summary is kept and listed on its
   own; nothing is merged or replaced.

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
