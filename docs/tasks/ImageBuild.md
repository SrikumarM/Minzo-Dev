# ImageBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Builds a container image from a Dockerfile and, when a registry connection is given, pushes it
with every tag. It is a smaller alternative to `ContainerImage@1` for agents that build images
without a local docker engine.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A BuildKit daemon the agent can reach, or the docker CLI with a docker engine. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `dockerRegistryServiceConnection` | — | connection:registry | — | — | No | Registry to push to. When it is empty, the image is only built. |
| `repository` | — | string | — | — | No | Repository in the registry, for example `acme/orders-api`. |
| `Dockerfile` | — | filePath | `Dockerfile` | — | Yes | Path of the Dockerfile. |
| `buildContext` | — | filePath | `.` | — | No | Build context folder. |
| `tags` | — | multiLine | `$(Build.BuildId)` | — | No | Tags to build and push, one per line. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task builds `Dockerfile` in `buildContext`, with one tag per line of `tags`. It uses
   BuildKit when a BuildKit daemon is reachable, and the docker CLI otherwise. How the agent
   finds the BuildKit daemon: TBD.
3. With `dockerRegistryServiceConnection` set, it logs in with the connection's credentials and
   pushes every tag. The password goes in through stdin, never on the command line.
4. Output lines go through the secret masker before they reach the log.
5. A missing Dockerfile, a failed build or a failed push fails the task.

## Examples

Build and push from an agent without a docker engine:

```yaml
steps:
  - task: ImageBuild@1
    inputs:
      dockerRegistryServiceConnection: internal-registry
      repository: acme/orders-api
      Dockerfile: src/OrdersApi/Dockerfile
      buildContext: src
      tags: |
        $(Build.BuildNumber)
        latest
```

## Migrating

See [task-map](../migration/task-map.md).
