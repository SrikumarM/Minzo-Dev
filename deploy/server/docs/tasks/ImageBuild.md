# ImageBuild@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Builds a container image from a Dockerfile and, when a registry connection is given, pushes it
with every tag. It is a smaller alternative to `ContainerImage@1` for agents that build images
without a local docker engine.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A BuildKit daemon the agent can reach and `buildctl` on `PATH`, or the docker CLI with a docker engine. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `dockerRegistryServiceConnection` | — | connection:registry | — | — | No | Registry to push to. When it is empty, the image is only built. |
| `repository` | — | string | — | — | No. Required with `dockerRegistryServiceConnection`. | Repository in the registry, for example `acme/orders-api`. Without a connection, it names the local image. |
| `Dockerfile` | — | filePath | `Dockerfile` | — | Yes | Path of the Dockerfile, relative to `$(System.DefaultWorkingDirectory)`. |
| `buildContext` | — | filePath | `.` | — | No | Build context folder, relative to `$(System.DefaultWorkingDirectory)`. |
| `tags` | — | multiLine | `$(Build.BuildId)` | — | No | Tags to build and push, one per line. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task builds `Dockerfile` in `buildContext`, with one image per line of `tags`:
   `<registry host>/<repository>:<tag>` with a connection, `<repository>:<tag>` without one,
   and no image name when `repository` is empty.
   - When the step's environment sets `BUILDKIT_HOST`, the address `buildctl` itself reads,
     such as `tcp://buildkitd:1234` or `unix:///run/buildkit/buildkitd.sock`, the task runs
     `buildctl build --frontend dockerfile.v0` against that daemon, with
     `--output type=image,name=<images>,push=true` when it pushes. Set `BUILDKIT_HOST` in the
     agent's environment, or in the step's `env:`. No docker engine is needed.
   - Otherwise it runs `docker build -f <Dockerfile> -t <image>... <buildContext>`, then
     `docker push <image>` for each image when it pushes.

   The task finds `buildctl` and `docker` on the step's `PATH`, so a client an earlier
   `InstallDocker@1` step put there is used.
3. With `dockerRegistryServiceConnection` set, it logs in and pushes every tag. The login is the
   one of `ContainerImage@1`: the connection's user name and password go into the registry
   entry of the job's own docker config, in `$(Agent.TempDirectory)`, which `docker` and
   `buildctl` both read through `DOCKER_CONFIG`. No `docker login` runs, so the password is on
   no command line and on no process's input. The agent empties the folder, and with it the
   login, when the job ends.
4. Output lines go through the secret masker before they reach the log.
5. A missing Dockerfile, a connection without `repository`, a failed build or a failed push
   fails the task.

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
