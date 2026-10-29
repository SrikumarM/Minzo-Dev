# RemoteTestAgentRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `TestPlatformRun@1` instead, in a deployment job that runs on an
> agent installed on each test machine.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `CI_ALLOW_REMOTE_LOGIN_TASKS=true`.

## Purpose

Runs functional tests on remote Windows test machines through the test agents that
`RemoteTestAgentDeploy@1` installed there. The tests come from test assemblies already copied
to the machines, or from a test plan.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agent. Windows test machines with a deployed test agent. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `testMachineGroup` | — | string | — | Up to 32 machines | Yes | Test machines: a comma-separated list of host names or IP addresses, each with an optional port, or an output variable of an earlier step that holds such a list. |
| `dropLocation` | — | string | — | A path on the test machines | Yes | Folder on the test machines where an earlier step copied the test binaries, for example `c:\tests` or `%systemdrive%\Tests`. |
| `testSelection` | — | pickList | `testAssembly` | `testAssembly`, `testPlan` | Yes | Run tests from assemblies, or from a test plan. |
| `testPlan` | — | string | — | A test plan id | Yes, when `testSelection` = `testPlan` | Test plan to run. Needs the test-plan store, which does not exist yet. |
| `testSuite` | — | string | — | A suite id | Yes, when `testSelection` = `testPlan` | Suite of `testPlan` to run. |
| `testConfiguration` | — | string | — | A configuration id | Yes, when `testSelection` = `testPlan` | Test configuration of `testPlan` to use. |
| `sourcefilters` | — | string | `**\*test*.dll` | Paths or wildcards, separated by `;` | Yes, when `testSelection` = `testAssembly` | Test assemblies to run. |
| `testFilterCriteria` | — | string | — | A test case filter | No. Shown when `testSelection` = `testAssembly`. | Filter that selects tests inside the assemblies, for example `Owner=james&Priority=1`. Same syntax as the test platform's `/TestCaseFilter` option. |
| `runSettingsFile` | — | filePath | — | A `.runsettings` or `.testsettings` file | No | Settings file for the test run. |
| `overrideRunParams` | — | string | — | `name=value` pairs, separated by `;` | No | Values that replace the `TestRunParameters` of a `.runsettings` file, or the `Properties` of a `.testsettings` file, for example `AppURL=$(DeployURL);Port=8080`. |
| `codeCoverageEnabled` | — | boolean | `false` | `true`, `false` | No | Collect code coverage. |
| `customSlicingEnabled` | — | boolean | `false` | `true`, `false` | No | Split the tests by number of machines rather than by number of test containers. Tests in one assembly can then run on several machines. |
| `testRunTitle` | — | string | — | — | No | Name of the test run. |
| `platform` | — | string | — | — | No | Build platform to report the tests against. |
| `configuration` | — | string | — | — | No | Build configuration to report the tests against. |
| `testConfigurations` | — | string | — | `<filter>:<id>` pairs, separated by `;` | No | Links a test case filter to a test configuration id, for example `FullyQualifiedName~Chrome:12`. `DefaultTestConfiguration:<id>` sets the id for the rest. |
| `autMachineGroup` | — | string | — | Comma-separated machines or an output variable | No | Machines that run the application under test, such as web server processes, for data collection. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline unless an admin sets
   `CI_ALLOW_REMOTE_LOGIN_TASKS=true`.
2. Resolve the machine lists in `testMachineGroup` and `autMachineGroup`.
3. Pick the tests: the assemblies that `sourcefilters` and `testFilterCriteria` select under
   `dropLocation`, or the tests of `testPlan`, `testSuite` and `testConfiguration`.
4. Split the tests across the machines, by test container or, with
   `customSlicingEnabled: true`, by machine count.
5. Ask the test agent on each machine to run its share, with `runSettingsFile`,
   `overrideRunParams` and code coverage when enabled.
6. Collect the results, report them under `testRunTitle`, `platform` and `configuration`, and
   publish them like `TestResultsPublish@1` does.
7. Any failed test fails the task.

## Examples

```yaml
steps:
  - task: RemoteTestAgentRun@1
    inputs:
      testMachineGroup: test01.example.internal,test02.example.internal
      dropLocation: c:\tests
      testSelection: testAssembly
      sourcefilters: '**\*FunctionalTests*.dll'
      testRunTitle: Functional tests
```

## Migrating

See [task-map](../migration/task-map.md).
