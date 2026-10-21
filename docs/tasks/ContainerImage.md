# ContainerImage@1

> Status: design specification (Phase A). Not implemented yet.

> Tier: T1. Implemented in v1.

## Purpose

Wraps the docker CLI to build, push, start and stop images and containers, and to log in to a
registry through a registry connection. It also covers plain image builds.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Any agent with the docker CLI and a reachable docker engine. The examples use Linux agents. |
| Automatic demands | TBD. Pools in the examples ask for the `docker` capability explicitly. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `containerRegistry` | — | connection:registry | — | — | No | Registry host and credentials. Needed for every command that signs in to a registry. |
| `repository` | — | string | — | — | No. Shown when `command` is not `login`, `logout`, `start` or `stop`. | Image repository in the registry, for example `acme/orders-api`. |
| `command` | — | pickList | `buildAndPush` | `buildAndPush`, `build`, `push`, `login`, `logout`, `start`, `stop` | Yes | What to do. |
| `Dockerfile` | — | filePath | `**/Dockerfile` | — | When `command` = `build` or `buildAndPush` | Dockerfile to build, as a path or glob. When the glob matches several files, the first match is used. |
| `buildContext` | — | filePath | `**` | — | No. Shown when `command` = `build` or `buildAndPush`. | Build context folder. `**` means the folder that holds the Dockerfile. |
| `tags` | — | multiLine | `$(Build.BuildId)` | — | No. Shown when `command` = `build`, `push` or `buildAndPush`. | Tags to build and push, one per line. |
| `arguments` | — | string | — | — | No. Shown when `command` is not `login`, `logout` or `buildAndPush`. | Extra arguments added to the docker command. Ignored by `buildAndPush`. |
| `addPipelineData` | — | boolean | `true` | `true`, `false` | No | Add OCI image labels with run data, such as the commit, repository and run. The exact label set: TBD. |
| `addBaseImageData` | — | boolean | `true` | `true`, `false` | No | Add OCI image labels with the base image's name and digest. |
| `container` | — | string | — | — | No. Shown when `command` = `start` or `stop`. | Container name or ID. |

## Outputs

| Output | Description |
|---|---|
| `DockerOutput` | Path of the file that holds the docker command's output. `buildAndPush` gives two paths on separate lines, one for the build and one for the push. Read it as `$(<stepName>.DockerOutput)`. |

## Behaviour

The full image name is the registry host from `containerRegistry` followed by `repository`.

| `command` | What the task does |
|---|---|
| `login` | Runs `docker login` with the connection's credentials. The password goes in through stdin (`--password-stdin`), never on the command line. The login stays for the later steps of the job. |
| `logout` | Runs `docker logout` for the connection's registry. |
| `build` | Runs `docker build` with `Dockerfile`, `buildContext`, one `-t` per tag, the OCI labels chosen by `addPipelineData` and `addBaseImageData`, and `arguments`. |
| `push` | Runs `docker push` for each tag. |
| `buildAndPush` | Builds as above, without `arguments`, then pushes every tag. |
| `start` | Runs `docker start <container>`. |
| `stop` | Runs `docker stop <container>`. |

1. The agent expands `$(var)` macros in the inputs.
2. For commands other than `login` and `logout`, with `containerRegistry` set, the task logs
   in before the command and logs out after it.
3. The task runs the command or commands in the table above.
4. Output lines go through the secret masker before they reach the log.
5. A `Dockerfile` pattern that matches nothing fails the task.
6. Any docker command that exits with a non-zero code fails the task.
7. The task sets `DockerOutput`.

Where the login state is stored, and whether it is cleared at the end of the job: TBD.

## Examples

Build and push with two tags (from the Docker fleet example):

```yaml
jobs:
  - job: Image
    pool: linux-docker-builds
    steps:
      - task: ContainerImage@1
        displayName: Build & push
        inputs:
          command: buildAndPush
          containerRegistry: internal-registry
          repository: acme/orders-api
          Dockerfile: Dockerfile
          tags: |
            $(Build.BuildNumber)
            latest
```

Build with a build argument, then push in a separate step:

```yaml
steps:
  - task: ContainerImage@1
    displayName: Build
    inputs:
      command: build
      containerRegistry: internal-registry
      repository: acme/orders-api
      Dockerfile: src/OrdersApi/Dockerfile
      buildContext: src
      arguments: --build-arg APP_VERSION=$(Build.BuildNumber)
      tags: $(Build.BuildNumber)
  - task: ContainerImage@1
    displayName: Push
    inputs:
      command: push
      containerRegistry: internal-registry
      repository: acme/orders-api
      tags: $(Build.BuildNumber)
```

Stop and start a container on a deployment target:

```yaml
steps:
  - task: ContainerImage@1
    displayName: Stop worker
    inputs:
      command: stop
      container: orders-worker
  - bash: ./migrate.sh
  - task: ContainerImage@1
    displayName: Start worker
    inputs:
      command: start
      container: orders-worker
```

## Migrating

See [task-map](../migration/task-map.md).
