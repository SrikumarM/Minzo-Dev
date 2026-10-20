# Docker@1

> Status: design specification (Phase A). Not implemented yet.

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

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `command` | pickList | `buildAndPush` | `buildAndPush`, `build`, `push`, `login`, `logout`, `start`, `stop` | No | What to do. |
| `containerRegistry` | connection:registry | TBD | A registry service connection | For `login` and `logout`. For other commands: TBD. | Registry host and credentials. |
| `repository` | string | TBD | — | For `buildAndPush`, `build` and `push`: TBD | Image repository in the registry, for example `acme/orders-api`. |
| `dockerfile` | filePath | `**/Dockerfile` | A path or glob | No | Dockerfile to build. Which file wins when the glob matches several: TBD. |
| `buildContext` | filePath | TBD | — | No | Build context folder. |
| `tags` | multiLine | `$(Build.BuildId)` | One tag per line | No | Tags to build and push. |
| `arguments` | string | TBD | — | No | Extra arguments added to the docker command. |
| `addPipelineData` | boolean | `true` | `true`, `false` | No | Add OCI image labels with run data (commit, repository, run and so on). The exact label set: TBD. |
| `container` | string | — | — | When `command` is `start` or `stop` | Container name or id. |

## Outputs

| Output | Description |
|---|---|
| `dockerOutput` | Output of the docker command. Whether this is the text itself or the path of a file that holds it: TBD. Read it as `$(<stepName>.dockerOutput)`. |

## Behaviour

The full image name is the registry host from `containerRegistry` followed by `repository`.

| `command` | What the task does |
|---|---|
| `login` | Runs `docker login` with the connection's credentials. The password goes in through stdin (`--password-stdin`), never on the command line. |
| `logout` | Runs `docker logout` for the connection's registry. |
| `build` | Runs `docker build` with `dockerfile`, `buildContext`, one `-t` per tag, the OCI labels when `addPipelineData: true`, and `arguments`. |
| `push` | Runs `docker push` for each tag. |
| `buildAndPush` | Logs in, builds as above, then pushes every tag. Whether it logs out at the end: TBD. |
| `start` | Runs `docker start <container>`. |
| `stop` | Runs `docker stop <container>`. |

1. The agent expands `$(var)` macros in the inputs.
2. The task runs the command or commands in the table above.
3. Output lines go through the secret masker before they reach the log.
4. Any docker command that exits with a non-zero code fails the task.
5. The task sets `dockerOutput`.

Where the login state is stored, and whether it is cleared at the end of the job: TBD.

## Examples

Build and push with two tags (from the Docker fleet example):

```yaml
jobs:
  - job: Image
    pool: linux-docker-builds
    steps:
      - task: Docker@1
        displayName: Build & push
        inputs:
          command: buildAndPush
          containerRegistry: internal-registry
          repository: acme/orders-api
          dockerfile: Dockerfile
          tags: |
            $(Build.BuildNumber)
            latest
```

Build with a build argument, then push in a separate step:

```yaml
steps:
  - task: Docker@1
    displayName: Build
    inputs:
      command: build
      containerRegistry: internal-registry
      repository: acme/orders-api
      dockerfile: src/OrdersApi/Dockerfile
      buildContext: src
      arguments: --build-arg APP_VERSION=$(Build.BuildNumber)
      tags: $(Build.BuildNumber)
  - task: Docker@1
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
  - task: Docker@1
    displayName: Stop worker
    inputs:
      command: stop
      container: orders-worker
  - bash: ./migrate.sh
  - task: Docker@1
    displayName: Start worker
    inputs:
      command: start
      container: orders-worker
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
