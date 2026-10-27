# InstallDocker@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Puts a chosen version of the docker CLI on the agent, so later steps in the job, such as
`ContainerImage@1`, use that client. It installs the client only, not a docker daemon.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

The installed CLI still needs a reachable docker daemon. Installing a daemon is out of scope.

## Inputs

`—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `dockerVersion` | — | string | `17.09.0-ce` | A docker CLI release number | Yes | Exact client version to install. |
| `releaseType` | — | pickList | `stable` | `stable`, `edge`, `test`, `nightly` | No | Release channel the version comes from. `nightly` has no Windows builds. |

## Outputs

None.

## Behaviour

1. Look for `dockerVersion` from `releaseType` in the tool cache under
   `$(Agent.ToolsDirectory)`. A complete cached copy is used as it is.
2. Otherwise download the static client archive for the agent's OS and architecture. The
   agent asks the server's externals mirror first and uses the upstream download site only
   when the mirror does not hold the file. Agents with no internet access therefore depend on
   the mirror. Mirror file names: TBD.
3. Extract the client into the tool cache and mark the folder complete, so a partial copy is
   never used.
4. Prepend the folder that holds `docker` to `PATH` for the later steps of the job.
5. The task fails when the version does not exist in the channel, when `nightly` is asked for
   on Windows, or when the download fails.

## Examples

Pin the client before building an image:

```yaml
steps:
  - task: InstallDocker@1
    inputs:
      dockerVersion: 27.3.1
  - script: docker version && docker build -t orders-api:$(Build.BuildNumber) .
    displayName: Build image with the pinned client
```

## Migrating

See [task-map](../migration/task-map.md).
