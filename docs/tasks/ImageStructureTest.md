# ImageStructureTest@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Pulls a container image from a registry and checks its structure with the open-source
`container-structure-test` tool: command output, file existence, file contents and image
metadata. The results are published to the run's Tests tab.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux. The task is not tested on Windows agents; it runs there only when `container-structure-test.exe` and a docker engine for the image's OS are present. |
| Automatic demands | None. The agent needs the docker CLI, a reachable docker engine, and `container-structure-test` on `PATH`: the task does not download it ([TD-176](../tech-debt.md#register)). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `dockerRegistryServiceConnection` | — | connection:registry | — | One registry connection | Yes | Registry to pull the image from, with its credentials. |
| `repository` | — | string | — | — | Yes | Image repository in the registry, for example `acme/orders-api`. |
| `tag` | — | string | `$(Build.BuildId)` | — | No | Image tag to pull and test. |
| `configFile` | — | filePath | — | A `.yaml` or `.json` file | Yes | File that defines the structure tests, relative to `$(System.DefaultWorkingDirectory)`. |
| `testRunTitle` | — | string | — | — | No | Name of the test run in the run's Tests tab. Empty: the image name. |
| `failTaskOnFailedTests` | — | boolean | `false` | `true`, `false` | No | Fail the task when any structure test fails. |

## Outputs

None.

## Behaviour

1. Log in to the registry of `dockerRegistryServiceConnection` as `ContainerImage@1` does: the
   connection's user name and password go into the registry entry of the job's own docker
   config, and no `docker login` runs, so the password is on no command line.
2. Pull `<registry host>/<repository>:<tag>` with `docker pull`.
3. Run `container-structure-test test --image <image> --config <configFile> --output junit
   --test-report <file>`, with `container-structure-test` from the step's `PATH`. The report is
   JUnit rather than the reference's JSON, so the agent reads it with the parser
   `TestResultsPublish@1` uses.
4. Publish the report as one test run named `testRunTitle`, like `TestResultsPublish@1` does.
   A publish the server refuses is a warning.
5. Any failed test fails the task when `failTaskOnFailedTests: true`. Otherwise failures only
   show in the Tests tab. `container-structure-test` exits non-zero when a test fails, so the
   task reads the report, not the exit code: a run that leaves no test in the report, such as
   one with an unreadable config file or an image that does not start, fails the task.
6. The pulled image stays in the docker engine's image store after the step, so later steps
   can run it. Remove it with `docker rmi` in a script step when disk space matters.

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
