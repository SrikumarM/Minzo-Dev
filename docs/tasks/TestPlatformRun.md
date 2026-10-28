# TestPlatformRun@1

> Status: implemented after v1, in the fifth Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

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
| Automatic demands | `Agent.OS -equals Windows`. Not the `testplatform` capability: `InstallTestPlatform@1` installs the test platform inside the job, after the agent was picked, so the task looks for it when it runs and fails with a clear message when it finds none. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

### Test selection

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | connection:cloud | — | One `cloud` connection that uses workload identity federation | No | Cloud identity that integration tests can use to call cloud services. Not supported (compile error): handing a cloud identity to the tests needs a provider adapter for `cloud` connections, which is backlog. |
| `testSelector` | — | pickList | `testAssemblies` | `testAssemblies`, `testPlan`, `testRun` | Yes | Pick tests from assemblies, from a test plan, or from a test run. `testPlan` and `testRun` need the test-plan store, which does not exist yet: both are not supported (compile error). |
| `testAssemblyVer2` | — | multiLine | `**\bin\**\*test.dll` and `**\bin\**\*tests.dll`, one per line | minimatch patterns, one per line. A line that starts with `!` excludes. | Yes, when `testSelector` = `testAssemblies` | Test files to run, relative to `searchFolder`. `.orderedtest` and `.webtest` files are accepted too. |
| `testPlan` | — | string | — | A test plan id | Yes, when `testSelector` = `testPlan` | Test plan with automated test cases. Not supported (compile error), like `testSelector: testPlan`. |
| `testSuite` | — | string | — | One or more suite ids | Yes, when `testSelector` = `testPlan` | Suites whose automated test cases to run. Not supported (compile error). |
| `testConfiguration` | — | string | — | A configuration id | Yes, when `testSelector` = `testPlan` | Test configuration to run under. Not supported (compile error). |
| `tcmTestRun` | — | string | `$(test.RunId)` | — | No. Shown when `testSelector` = `testRun`. | Test run whose tests to execute. Not supported (compile error): the platform has no test-plan store and does not define `test.RunId`. |
| `searchFolder` | — | filePath | `$(System.DefaultWorkingDirectory)` | — | Yes | Folder to search for the test files. |
| `resultsFolder` | — | filePath | `$(Agent.TempDirectory)\TestResults` | — | No | Folder for the result files. A relative path starts at `$(Agent.TempDirectory)`. The task empties it before the tests start. The default folder is also cleaned when the run ends. |
| `testFiltercriteria` | — | string | — | A test case filter | No. Shown when `testSelector` = `testAssemblies`. | Extra filter on the tests in the assemblies, for example `Priority=1\|Name=MyTestMethod`. A leading `-` negates a condition. |
| `runOnlyImpactedTests` | — | boolean | `False` | `true`, `false` | No. Shown when `testSelector` = `testAssemblies`. | Run only the tests that the change affects. Accepted, but the platform keeps no mappings between tests and code, so every selected test runs and the log says so. |
| `runAllTestsAfterXBuilds` | — | string | `50` | A whole number | No. Shown when `testSelector` = `testAssemblies` and `runOnlyImpactedTests` = `true`. | After this many runs, run all tests to refresh the test-to-code mapping. Accepted and not read: every run runs all tests. |
| `uiTests` | — | boolean | `false` | `true`, `false` | No | The tests include UI tests. This only reminds you that the agent must run interactively with auto-logon; the task does not set that up. |

### Execution options

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `testPlatformLocationMethod` | — | pickList | `version` | `version`, `location` (a given path) | No | Find the test platform by version, or by path. |
| `testPlatformVersion` | — | pickList | `latest` | `latest`, `18.0`, `17.0`, `16.0`, `15.0`, `14.0`, `toolsInstaller` | No. Shown when `testPlatformLocationMethod` = `version`. | Test platform version. `latest` takes the copy that `InstallTestPlatform@1` installed earlier in the job, else the newest Visual Studio with its testing tools that `vswhere.exe` finds. A number takes that Visual Studio version. `toolsInstaller` takes only the `InstallTestPlatform@1` copy (`TestPlatform.Location`). |
| `testPlatformLocation` | — | filePath | — | — | When `testPlatformLocationMethod` = `location` | Path to the test platform console runner, `vstest.console.exe`, or the folder that holds it. |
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
| `batchingBasedOnExecutionTimeOption` | — | pickList | `autoBatchSize` | `autoBatchSize` (work out the time), `customTimeBatchSize` (give a time per batch) | No. Shown when `distributionBatchType` = `basedOnExecutionTime`. | Batch time rule. Batches are built so each takes about the same time. Accepted and not read: the platform keeps no past running times, and assemblies are split by position ([TD-160](../tech-debt.md#register)). |
| `customRunTimePerBatchValue` | — | string | `60` | Seconds | Yes, when `distributionBatchType` = `basedOnExecutionTime` and `batchingBasedOnExecutionTimeOption` = `customTimeBatchSize` | Running time per batch, in seconds. |
| `dontDistribute` | — | boolean | `False` | `true`, `false` | No | In a `strategy: parallel` job, run every selected test on every agent instead of splitting them. No effect in a job without parallelism. The task cannot tell a matrix leg from a parallel slot, so a matrix job sets `dontDistribute: true` to run every test in each leg ([TD-160](../tech-debt.md#register)). |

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
   - `testPlatformLocationMethod: location`: the runner at `testPlatformLocation`, a file or
     the folder that holds `vstest.console.exe`.
   - `testPlatformVersion: toolsInstaller`: the copy that `InstallTestPlatform@1` installed
     earlier in the job, from the `TestPlatform.Location` variable.
   - `latest`: that copy when there is one, else the newest Visual Studio with its testing tools
     that `vswhere.exe` finds. A version number asks `vswhere.exe` for that major version.
   - Not found: the task fails, naming the three ways to provide one.
2. Empty `resultsFolder`. A relative path starts at `$(Agent.TempDirectory)`.
3. Select the tests: match `testAssemblyVer2` under `searchFolder`. `testFiltercriteria` goes
   to the runner as `/TestCaseFilter`. No match: a warning, and the task succeeds, unless
   `failOnMinTestsNotRun: true`.
4. When `System.TotalJobsInPhase` is above 1 and `dontDistribute` is not set, keep every
   N-th assembly from this copy's `System.JobPositionInPhase`. Every `distributionBatchType`
   splits by assembly this way ([TD-160](../tech-debt.md#register)).
5. Run the runner once with the assemblies and `/logger:trx`, `/ResultsDirectory`,
   `runSettingsFile` (`/Settings`), `pathtoCustomTestAdapters` (`/TestAdapterPath`),
   `runInParallel` (`/Parallel`), `runTestsInIsolation` (`/InIsolation`),
   `codeCoverageEnabled` (`/EnableCodeCoverage`) and `otherConsoleOptions`, which is ignored
   when the assemblies are split. `overrideTestrunParameters` pairs become
   `TestRunParameters.Parameter(name="…", value="…")` run settings after `--`.
6. With `diagnosticsEnabled: true`, add `/Blame`: with a mini dump on a crash for
   `onAbortOnly`, always for `always`, and without one for `never`.
7. With `rerunFailedTests: true`, run the failed tests again with `/Tests:<names>`, which
   replaces `testFiltercriteria`, until they pass or `rerunMaxAttempts` attempts ran in all.
   Skip the reruns when the failures pass the `rerunType` threshold, or when more than 50 tests
   failed, since only 50 names are kept.
8. Unless `donotPublishTestResults: true`, publish the TRX files of each attempt as one test run
   like `TestResultsPublish@1` does, under `testRunTitle` (later attempts add
   "(attempt N)"), `platform` and `configuration`. With `publishRunAttachments: true`, attach
   the TRX files as an artifact of the run. A failure to publish is a warning.
9. The task fails when:
   - any test still fails after the reruns;
   - `failOnMinTestsNotRun: true` and fewer than `minimumExpectedTests` tests passed or failed
     in the first attempt;
   - the runner exits with an error that no failed test explains.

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
