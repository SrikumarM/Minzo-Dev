# TestResultsPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Reads test result files that a test runner wrote, in JUnit, NUnit, TRX, xUnit or CTest format,
and publishes them as test runs in the run's Tests tab. Any runner that writes one of these
formats works.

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
| `testResultsFormat` | `testRunner` | pickList | `JUnit` | `JUnit`, `NUnit`, `TRX`, `XUnit`, `CTest` | Yes | Format of the result files. `NUnit` covers NUnit 2 and 3; `XUnit` covers xUnit 2. `TRX` is the test platform's XML format, whichever runner wrote it. |
| `testResultsFiles` | — | multiLine | `**/TEST-*.xml` | Paths or minimatch patterns, one per line. A line that starts with `!` excludes. | Yes | Result files to publish, for example `**/TEST-*.xml`, or `**/*.trx` for `TRX`. |
| `searchFolder` | — | filePath | `$(System.DefaultWorkingDirectory)` | — | No | Folder that `testResultsFiles` is matched against. |
| `mergeTestResults` | — | boolean | `false` | `true`, `false` | No | Put the results of all files into one test run instead of one run per file. More than 100 files are always merged. Merge only files from the same framework, so durations add up correctly. |
| `failTaskOnFailedTests` | — | boolean | `false` | `true`, `false` | No | Fail the task when any test in the files failed. By default the task only publishes. |
| `failTaskOnFailureToPublishResults` | — | boolean | `false` | `true`, `false` | No | Fail the task when publishing the results fails. |
| `failTaskOnMissingResultsFile` | — | boolean | `false` | `true`, `false` | No | Fail the task when no result file matches. |
| `testRunTitle` | — | string | — | — | No | Name of the test run. Variables are allowed. |
| `buildPlatform` | `platform` | string | — | — | No | Build platform to report the run against, such as `x64` or `x86`. |
| `buildConfiguration` | `configuration` | string | — | — | No | Build configuration to report the run against, such as `Debug` or `Release`. |
| `publishRunAttachments` | — | boolean | `true` | `true`, `false` | No | Attach the result files themselves to the test run. |

## Outputs

None.

## Behaviour

1. Match `testResultsFiles` under `searchFolder`. No match:
   - `failTaskOnMissingResultsFile: true`: the task fails.
   - Otherwise, the task logs a warning and succeeds.
2. Parse each file with the `testResultsFormat` parser. A file that does not parse: TBD
   (warning or failure).
3. Group the results:
   - `mergeTestResults: true`, or more than 100 files: one test run.
   - Otherwise: one test run per file.
4. Name each run `testRunTitle` when set. Tag it with `buildPlatform` and
   `buildConfiguration`.
5. Upload the runs to the server. With `publishRunAttachments: true`, attach the source
   files. Where the server stores results and attachments: TBD.
6. The task fails when:
   - publishing fails and `failTaskOnFailureToPublishResults: true`;
   - any test failed and `failTaskOnFailedTests: true`.

## Examples

Publish JUnit results and fail on test failures:

```yaml
steps:
  - script: ./gradlew test
    continueOnError: true
  - task: TestResultsPublish@1
    condition: succeededOrFailed()
    inputs:
      testResultsFormat: JUnit
      testResultsFiles: '**/build/test-results/**/TEST-*.xml'
      failTaskOnFailedTests: true
```

Publish TRX files from several test projects as one run:

```yaml
steps:
  - task: TestResultsPublish@1
    inputs:
      testResultsFormat: TRX
      testResultsFiles: |
        **/*.trx
        !**/obj/**
      searchFolder: $(Agent.TempDirectory)
      mergeTestResults: true
      testRunTitle: Unit tests $(Build.BuildNumber)
      buildConfiguration: Release
```

## Migrating

See [task-map](../migration/task-map.md).
