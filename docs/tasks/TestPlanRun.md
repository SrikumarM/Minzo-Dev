# TestPlanRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> This task needs a platform test-plan store, with test plans, suites, configurations and test
> points. That store does not exist yet, so the task is backlog. Until then, run the tests in
> a script step and publish the results with `TestResultsPublish@1`.

## Purpose

Runs the test points of a test plan. For automated test cases, it runs the linked automated
tests with Maven, Gradle, PyTest or Jest and reports each outcome back to its test point. It can
also start manual test points.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The chosen test framework (Maven, Gradle, Python with PyTest, or Node.js with Jest) must be on the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `testSelector` | — | pickList | — | `manualTests`, `automatedTests` | Yes | Run the manual test points, or the test points that have an automated test linked. |
| `testPlanOrRunSelector` | — | pickList | `testPlan` | `testPlan`, `testRun` | Yes | Pick the tests from a test plan, or from an existing test run. Use `testRun` only when a run is started from the test-plan store, not in a normal CI/CD run. |
| `testRunId` | — | string | `$(test.RunId)` | — | Yes, when `testPlanOrRunSelector` = `testRun` | Test run to execute. Leave the default: the test-plan store fills it in when it starts the run. Whether the platform defines `test.RunId`: TBD. |
| `testPlan` | — | string | — | A test plan id | Yes, when `testPlanOrRunSelector` = `testPlan` | Test plan that holds the suites. |
| `testSuite` | — | string | — | One or more suite ids | Yes, when `testPlanOrRunSelector` = `testPlan` | Suites whose test cases to run. |
| `testConfiguration` | — | string | — | A configuration id | Yes | Test configuration to run the test points under. |
| `testLanguageInput` | — | pickList | — | `JavaMaven`, `JavaGradle`, `Python` (PyTest), `JavaScriptJest` | No | Framework and language of the automated tests. |
| `pomFilePath` | — | filePath | — | — | No. Shown when `testLanguageInput` = `JavaMaven`. | Maven `pom.xml`, relative to the repository root. |
| `gradleFilePath` | — | filePath | — | — | No. Shown when `testLanguageInput` = `JavaGradle`. | `build.gradle` file, relative to the repository root. |
| `publishRunAttachments` | — | boolean | `true` | `true`, `false` | No | Upload logs and other diagnostic files from the test run. |
| `failTaskOnFailedTests` | — | boolean | `true` | `true`, `false` | No | Fail the task when any test fails. |
| `failTaskOnFailureToPublishResults` | — | boolean | `false` | `true`, `false` | No | Fail the task when the results cannot be published, even in part. |
| `failTaskOnMissingResultsFile` | — | boolean | `false` | `true`, `false` | No | Fail the task when the tests produce no result file. |

## Outputs

None.

## Behaviour

1. Collect the test points:
   - `testPlanOrRunSelector: testPlan`: the points of `testSuite` in `testPlan` under
     `testConfiguration`.
   - `testPlanOrRunSelector: testRun`: the points of the run in `testRunId`.
2. `testSelector: manualTests`: mark the manual points as ready for testers. What the task
   waits for: TBD.
3. `testSelector: automatedTests`:
   - Build a test filter from the automated tests linked to the points.
   - Run them with the tool from `testLanguageInput`, using `pomFilePath` or `gradleFilePath`
     where given.
   - Read the result files and map each result back to its test point.
4. Publish the outcomes to the test-plan store and to the run's Tests tab. With
   `publishRunAttachments: true`, upload the diagnostic files too.
5. The task fails when:
   - any test fails and `failTaskOnFailedTests: true`;
   - publishing fails and `failTaskOnFailureToPublishResults: true`;
   - no result file exists and `failTaskOnMissingResultsFile: true`.

## Examples

Run the automated tests of one suite with Maven:

```yaml
steps:
  - task: TestPlanRun@1
    inputs:
      testSelector: automatedTests
      testPlanOrRunSelector: testPlan
      testPlan: '42'
      testSuite: '43'
      testConfiguration: '7'
      testLanguageInput: JavaMaven
      pomFilePath: pom.xml
```

## Migrating

See [task-map](../migration/task-map.md).
