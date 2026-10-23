# TestPlatformRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Runs unit and functional tests with the .NET test platform console runner. Any framework that
has a test platform adapter works: MSTest, xUnit, NUnit and others. The task can split tests
across the agents of a `strategy: parallel` job, rerun failed tests, and collect coverage and
diagnostics. It publishes the results to the run's Tests tab.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows. The agent needs .NET Framework 4.6.2 or later. |
| Automatic demands | `testplatform`: the agent has the test platform, either detected at startup or installed earlier in the job by `InstallTestPlatform@1`. The capability name is not final. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

### Test selection

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | connection:cloud | — | One `cloud` connection that uses workload identity federation | No | Cloud identity that integration tests can use to call cloud services. How the tests receive it: TBD. |
| `testSelector` | — | pickList | `testAssemblies` | `testAssemblies`, `testPlan`, `testRun` | Yes | Pick tests from assemblies, from a test plan, or from a test run. `testPlan` and `testRun` need the test-plan store, which does not exist yet. Do not use `testRun` in a normal CI/CD run. |
| `testAssemblyVer2` | — | multiLine | `**\bin\**\*test.dll` and `**\bin\**\*tests.dll`, one per line | minimatch patterns, one per line. A line that starts with `!` excludes. | Yes, when `testSelector` = `testAssemblies` | Test files to run, relative to `searchFolder`. `.orderedtest` and `.webtest` files are accepted too. |
| `testPlan` | — | string | — | A test plan id | Yes, when `testSelector` = `testPlan` | Test plan with automated test cases. |
| `testSuite` | — | string | — | One or more suite ids | Yes, when `testSelector` = `testPlan` | Suites whose automated test cases to run. |
| `testConfiguration` | — | string | — | A configuration id | Yes, when `testSelector` = `testPlan` | Test configuration to run under. |
| `tcmTestRun` | — | string | `$(test.RunId)` | — | No. Shown when `testSelector` = `testRun`. | Test run whose tests to execute. The test-plan store fills it in. Whether the platform defines `test.RunId`: TBD. |
| `searchFolder` | — | filePath | `$(System.DefaultWorkingDirectory)` | — | Yes | Folder to search for the test files. |
| `resultsFolder` | — | filePath | `$(Agent.TempDirectory)\TestResults` | — | No | Folder for the result files. A relative path starts at `$(Agent.TempDirectory)`. The task empties it before the tests start. The default folder is also cleaned when the run ends. |
| `testFiltercriteria` | — | string | — | A test case filter | No. Shown when `testSelector` = `testAssemblies`. | Extra filter on the tests in the assemblies, for example `Priority=1\|Name=MyTestMethod`. A leading `-` negates a condition. |
| `runOnlyImpactedTests` | — | boolean | `False` | `true`, `false` | No. Shown when `testSelector` = `testAssemblies`. | Run only the tests that the change affects. Needs stored mappings between tests and code, which the platform does not keep yet: TBD. |
| `runAllTestsAfterXBuilds` | — | string | `50` | A whole number | No. Shown when `testSelector` = `testAssemblies` and `runOnlyImpactedTests` = `true`. | After this many runs, run all tests to refresh the test-to-code mapping. |
| `uiTests` | — | boolean | `false` | `true`, `false` | No | The tests include UI tests. This only reminds you that the agent must run interactively with auto-logon; the task does not set that up. |

### Execution options

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `testPlatformLocationMethod` | — | pickList | `version` | `version`, `location` (a given path) | No | Find the test platform by version, or by path. |
| `testPlatformVersion` | — | pickList | `latest` | `latest`, `18.0`, `17.0`, `16.0`, `15.0`, `14.0`, `toolsInstaller` | No. Shown when `testPlatformLocationMethod` = `version`. | Test platform version. `latest` takes the newest installed version from the list. `toolsInstaller` takes the copy that `InstallTestPlatform@1` installed earlier in the job. |
| `testPlatformLocation` | — | filePath | — | — | No. Shown when `testPlatformLocationMethod` = `location`. | Path to the test platform console runner. |
| `runSettingsFile` | — | filePath | — | A `.runsettings` or `.testsettings` file | No | Settings file for the run. Prefer `.runsettings` for all test types. |
| `overrideTestrunParameters` | — | string | — | `-name value` pairs | No | Values that replace the `TestRunParameters` of a `.runsettings` file, or the `Properties` of a `.testsettings` file, for example `-key1 value1 -key2 value2`. |
| `pathtoCustomTestAdapters` | — | filePath | — | — | No | Folder with extra test adapters. Adapters next to the test assemblies are found without it. |
| `runInParallel` | — | boolean | `False` | `true`, `false` | No | Run tests in parallel on the cores of the machine. Overrides `MaxCpuCount` in the settings file. |
| `runTestsInIsolation` | — | boolean | `False` | `true`, `false` | No | Run the tests in a separate process. Fewer runner crashes, but slower. Not available in a `strategy: parallel` job. |
| `codeCoverageEnabled` | — | boolean | `False` | `true`, `false` | No | Collect code coverage during the run. |
| `otherConsoleOptions` | — | string | — | — | No | Extra options for the console runner. Ignored in a `strategy: parallel` job, with `testPlan` or `testRun`, and with custom batching. Use a settings file there. |
| `diagnosticsEnabled` | — | boolean | `false` | `true`, `false` | No | Collect diagnostics when the run crashes. The task attaches a sequence file that shows the order in which tests ran, to help find the test that caused the crash. |
| `collectDumpOn` | — | pickList | `onAbortOnly` | `onAbortOnly`, `always`, `never` | No. Shown when `diagnosticsEnabled` = `true`. | When to collect a mini dump of the test process and attach it to the run. |
| `rerunFailedTests` | — | boolean | `False` | `true`, `false` | No | Run failed tests again until they pass or `rerunMaxAttempts` is reached. |
| `rerunType` | — | pickList | `basedOnTestFailurePercentage` | `basedOnTestFailurePercentage` (% failure), `basedOnTestFailureCount` (# of failed tests) | No. Shown when `rerunFailedTests` = `true`. | Kind of threshold above which the task does not rerun, for example when an environment fault fails most tests. |
| `rerunFailedThreshold` | — | string | `30` | A percentage | No. Shown when `rerunFailedTests` = `true` and `rerunType` = `basedOnTestFailurePercentage`. | Skip reruns when more than this percentage of tests failed. |
| `rerunFailedTestCasesMaxLimit` | — | string | `5` | A whole number | No. Shown when `rerunFailedTests` = `true` and `rerunType` = `basedOnTestFailureCount`. | Skip reruns when more than this many tests failed. |
| `rerunMaxAttempts` | — | string | `3` | A whole number | No. Shown when `rerunFailedTests` = `true`. | Highest number of attempts for a failed test. A test that passes is not run again. |

### Advanced execution options

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `distributionBatchType` | — | pickList | `basedOnTestCases` | `basedOnTestCases` (number of tests and agents), `basedOnExecutionTime` (past running time), `basedOnAssembly` (test assemblies) | No | How the task groups tests into batches. In a `strategy: parallel` job, each agent takes free batches until none are left. |
| `batchingBasedOnAgentsOption` | — | pickList | `autoBatchSize` | `autoBatchSize` (work out the size), `customBatchSize` (give a size) | No. Shown when `distributionBatchType` = `basedOnTestCases`. | Batch size rule. The automatic size is the number of tests divided by the number of agents. |
| `customBatchSizeValue` | — | string | `10` | A whole number | Yes, when `distributionBatchType` = `basedOnTestCases` and `batchingBasedOnAgentsOption` = `customBatchSize` | Tests per batch. |
| `batchingBasedOnExecutionTimeOption` | — | pickList | `autoBatchSize` | `autoBatchSize` (work out the time), `customTimeBatchSize` (give a time per batch) | No. Shown when `distributionBatchType` = `basedOnExecutionTime`. | Batch time rule. Batches are built so each takes about the same time. Past running times come from earlier runs: where they are stored is TBD. |
| `customRunTimePerBatchValue` | — | string | `60` | Seconds | Yes, when `distributionBatchType` = `basedOnExecutionTime` and `batchingBasedOnExecutionTimeOption` = `customTimeBatchSize` | Running time per batch, in seconds. |
| `dontDistribute` | — | boolean | `False` | `true`, `false` | No | In a `strategy: parallel` job, run every selected test on every agent instead of splitting them. No effect in a job without parallelism or with a matrix. |

### Reporting options

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `testRunTitle` | — | string | — | — | No | Name of the test run. |
| `platform` | — | string | — | — | No | Build platform to report the tests against, such as `x64`. |
| `configuration` | — | string | — | — | No | Build configuration to report the tests against, such as `Release`. |
| `publishRunAttachments` | — | boolean | `true` | `true`, `false` | No | Publish the run-level attachments. |
| `donotPublishTestResults` | — | boolean | `false` | `true`, `false` | No. Shown when `runInParallel` = `false`. | Do not publish the results from this task. Publish them later with `TestResultsPublish@1`. |
| `failOnMinTestsNotRun` | — | boolean | `False` | `true`, `false` | No | Fail the task when fewer than `minimumExpectedTests` tests ran. This catches a change that makes the runner miss tests. |
| `minimumExpectedTests` | — | string | `1` | A whole number | No. Shown when `failOnMinTestsNotRun` = `true`. | Lowest number of tests that must run. Passed, failed and aborted tests count. |

## Outputs

None.

## Behaviour

1. Find the test platform:
   - `testPlatformLocationMethod: version`: the `testPlatformVersion` copy, or the newest
     installed one for `latest`, or the `InstallTestPlatform@1` copy for `toolsInstaller`.
   - `testPlatformLocationMethod: location`: the runner at `testPlatformLocation`.
   - Not found: the task fails.
2. Empty `resultsFolder`.
3. Select the tests:
   - `testAssemblies`: match `testAssemblyVer2` under `searchFolder`, then apply
     `testFiltercriteria`.
   - `testPlan` or `testRun`: read the automated tests from the test-plan store (backlog).
4. In a `strategy: parallel` job, split the tests into batches by `distributionBatchType` and
   share them across the agents, unless `dontDistribute: true`. Each agent uses
   `System.JobPositionInPhase` and `System.TotalJobsInPhase` to take its share.
5. Run the tests with `runSettingsFile`, `overrideTestrunParameters`,
   `pathtoCustomTestAdapters`, `runInParallel`, `runTestsInIsolation`, `codeCoverageEnabled`
   and `otherConsoleOptions`.
6. With `diagnosticsEnabled: true`, collect the sequence file, and a mini dump as
   `collectDumpOn` says.
7. With `rerunFailedTests: true`, rerun the failed tests up to `rerunMaxAttempts` times. Skip
   the reruns when the failures pass the `rerunType` threshold.
8. Unless `donotPublishTestResults: true`, publish the results like `TestResultsPublish@1`
   with `TRX` does, under `testRunTitle`, `platform` and `configuration`. With
   `publishRunAttachments: true`, attach the run files.
9. The task fails when:
   - any test still fails after the reruns;
   - `failOnMinTestsNotRun: true` and fewer than `minimumExpectedTests` tests ran;
   - the runner exits with an error.

## Examples

Run unit tests with coverage and one round of reruns:

```yaml
steps:
  - task: TestPlatformRun@1
    inputs:
      testSelector: testAssemblies
      testAssemblyVer2: |
        **\*Tests.dll
        !**\*TestAdapter.dll
        !**\obj\**
      searchFolder: $(Build.BinariesDirectory)
      codeCoverageEnabled: true
      rerunFailedTests: true
      rerunMaxAttempts: '2'
      testRunTitle: Unit tests
      configuration: Release
```

Split the tests across four agents with a test platform from the installer:

```yaml
jobs:
  - job: tests
    strategy:
      parallel: 4
    steps:
      - task: InstallTestPlatform@1
      - task: TestPlatformRun@1
        inputs:
          testAssemblyVer2: '**\*IntegrationTests.dll'
          testPlatformVersion: toolsInstaller
          distributionBatchType: basedOnAssembly
          failOnMinTestsNotRun: true
          minimumExpectedTests: '50'
```

## Migrating

See [task-map](../migration/task-map.md).
