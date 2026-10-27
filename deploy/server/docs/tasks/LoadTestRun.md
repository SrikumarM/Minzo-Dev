# LoadTestRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.

> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Starts an Apache JMeter load test in a managed load-testing service, waits for it to finish, and
fails the step when the test's pass/fail criteria are not met. Use it to catch performance
regressions before a release.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. What the provider adapter needs on the agent (a CLI or a module): TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `connectedServiceNameCloud` | connection:cloud | — | One `cloud` connection | Yes | Cloud account that owns the load-test resource. |
| `loadTestConfigFile` | — | filePath | — | — | Yes | YAML file that describes the load test. A relative path starts at the default working directory. |
| `resourceGroup` | — | string | — | — | Yes | Resource group, or the provider's equivalent, that holds the load-test resource. |
| `loadTestResource` | — | string | — | — | Yes | Name of an existing load-test resource. |
| `loadTestRunName` | — | string | — | — | No | Name to give this test run. |
| `loadTestRunDescription` | — | string | — | — | No | Description to give this test run. |
| `secrets` | — | string | — | A JSON array of `{"name": ..., "value": ...}` objects | No | Secrets for the JMeter script. Each `name` must match a secret the script reads. Take each `value` from a secret variable. |
| `env` | — | string | — | A JSON array of `{"name": ..., "value": ...}` objects | No | Environment variables for the JMeter script. Each `name` must match a variable the script reads. |
| `overrideParameters` | — | string | — | A JSON object | No | Values that replace those in `loadTestConfigFile`, such as `testId`, `displayName`, `description`, `engineInstances` and `autoStop`. |
| `outputVariableName` | — | string | `LoadTestOutputVar` | A variable name | No | Name of the output variable that receives the test run id. |
| `waitForCompletion` | — | boolean | `true` | `true`, `false` | No | Wait until the test run ends before the step finishes. |

## Outputs

Read it as `$(<stepName>.<name>)`.

| Output | Description |
|---|---|
| The value of `outputVariableName` (default `LoadTestOutputVar`) | Id of the test run. |

## Behaviour

1. Sign in through `cloudConnection`.
2. Read `loadTestConfigFile`, apply `overrideParameters`, and create or update the test in
   `loadTestResource`.
3. Start a run with `loadTestRunName`, `loadTestRunDescription`, `secrets` and `env`. The
   secret masker hides the `secrets` values in the log.
4. Set the output variable named in `outputVariableName` to the run id.
5. With `waitForCompletion: true`:
   - Poll the run until it ends.
   - The run fails, or any test criterion fails: the task fails.
   - Otherwise the task succeeds.
6. With `waitForCompletion: false`, the task succeeds once the run has started.
7. How results and reports are attached to the platform run: TBD.

## Examples

```yaml
steps:
  - task: LoadTestRun@1
    name: load
    inputs:
      cloudConnection: perf-account
      loadTestConfigFile: perf/checkout.yaml
      resourceGroup: perf-tests
      loadTestResource: checkout-load
      loadTestRunName: checkout-$(Build.BuildNumber)
      env: |
        [{"name": "target_host", "value": "staging.example.internal"}]
      secrets: |
        [{"name": "api_key", "value": "$(perfApiKey)"}]
  - script: echo "Load test run $(load.LoadTestOutputVar)"
```

## Migrating

See [task-map](../migration/task-map.md).
