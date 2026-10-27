# ImageStructureTest@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

## Purpose

Pulls a container image from a registry and checks its structure with the open-source
`container-structure-test` tool: command output, file existence, file contents and image
metadata. The results are published to the run's Tests tab.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux. Windows agents: TBD. |
| Automatic demands | None. The agent needs the docker CLI and a reachable docker engine. Whether the task downloads `container-structure-test` or expects it on `PATH`: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `dockerRegistryServiceConnection` | — | connection:registry | — | One registry connection | Yes | Registry to pull the image from, with its credentials. |
| `repository` | — | string | — | — | Yes | Image repository in the registry, for example `acme/orders-api`. |
| `tag` | — | string | `$(Build.BuildId)` | — | No | Image tag to pull and test. |
| `configFile` | — | filePath | — | A `.yaml` or `.json` file | Yes | File that defines the structure tests. |
| `testRunTitle` | — | string | — | — | No | Name of the test run in the run's Tests tab. |
| `failTaskOnFailedTests` | — | boolean | `false` | `true`, `false` | No | Fail the task when any structure test fails. |

## Outputs

None.

## Behaviour

1. Log in to the registry of `dockerRegistryServiceConnection`. The password goes in through
   stdin, never on the command line.
2. Pull `<registry>/<repository>:<tag>`.
3. Run `container-structure-test test --image <image> --config <configFile>` with JSON
   output.
4. Turn the JSON report into a test run named `testRunTitle`, and publish it like
   `TestResultsPublish@1` does.
5. Any failed test fails the task when `failTaskOnFailedTests: true`. Otherwise failures only
   show in the Tests tab.
6. Whether the task removes the pulled image afterwards: TBD.

## Examples

```yaml
steps:
  - task: ImageStructureTest@1
    inputs:
      dockerRegistryServiceConnection: registry-internal
      repository: acme/orders-api
      tag: $(Build.BuildId)
      configFile: test/structure.yaml
      testRunTitle: orders-api image structure
      failTaskOnFailedTests: true
```

## Migrating

See [task-map](../migration/task-map.md).
