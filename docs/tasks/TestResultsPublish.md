# TestResultsPublish@1

> Status: implemented after v1, in the fifth Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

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
2. Parse each file with the `testResultsFormat` parser on the agent. A file that does not
   parse, or whose root element is not the format's, is left out with a warning; the task goes
   on with the other files.
3. Group the results:
   - `mergeTestResults: true`, or more than 100 files: one test run.
   - Otherwise: one test run per file.
4. Name each run `testRunTitle` when set, with `_1`, `_2` and so on when there is more than one
   run. Without a title, a run is named after its file, and a merged run "`<format>` test
   results". Tag it with `buildPlatform` and `buildConfiguration`.
5. With `publishRunAttachments: true`, publish the result files as an artifact of the run named
   `TestResults_<dispatch>_<step>_<random>`. A failed upload is a warning and the runs are still
   sent, without the artifact.
6. Send each run to the server: its passed, failed and skipped counts (skipped counts every
   test that neither passed nor failed), its duration, and its first 50 failed cases with name,
   class, message (up to 4 KiB) and stack trace (up to 8 KiB), masked. The server keeps them per
   job in its test-results store and shows them in the run page's **Tests** tab
   ([web-ui.md](../web-ui.md#tests)). They are deleted with the job's logs by log retention
   ([agent-protocol.md](../api/agent-protocol.md#post-dispatchesidtests)).
7. The task fails when:
   - publishing fails and `failTaskOnFailureToPublishResults: true` (otherwise a warning);
   - any test failed and `failTaskOnFailedTests: true`.

Format notes: `NUnit` reads `<test-run>` (NUnit 3) and `<test-results>` (NUnit 2); `XUnit` reads
`<assemblies>` and `<assembly>`; `TRX` takes each failed case's class from the file's test
definitions; `CTest` reads the `Test.xml` that `ctest -T Test` writes, with the test's output as
the stack. A file is read as UTF-8 whatever encoding it declares, so a UTF-16 file does not parse
([TD-158](../tech-debt.md#register)).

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
