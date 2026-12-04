# Docker@1

> Status: implemented in milestone M12.

> Tier: T1. Implemented in v1.

> Formerly `Container@1` (ADR 0064), and before that `ContainerImage@1` (ADR 0053). `ContainerImage@1`
> still compiles, as `Docker@1` with a warning; `Container@1` does not.

## Purpose

Wraps the docker CLI to build, push, start and stop images and containers, and to log in to a
registry through a registry connection. It also covers plain image builds.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Any agent with the docker CLI and a reachable docker engine. The examples use Linux agents. |
| Automatic demands | `docker`. The server adds it to every dispatch of a job with this step that any agent of its pool may claim, so the job goes only to agents that report the `docker` capability. A dispatch pinned to one deployment target gets no added demand: a target without docker fails at the step instead of waiting. |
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
| `addPipelineData` | — | boolean | `true` | `true`, `false` | No | Add OCI image labels with run data: `org.opencontainers.image.source` (`Build.Repository.Uri`), `org.opencontainers.image.revision` (`Build.SourceVersion`), `org.opencontainers.image.version` (`Build.BuildNumber`) and `org.opencontainers.image.title` (`Build.DefinitionName`). A label whose variable is empty is left out. |
| `addBaseImageData` | — | boolean | `true` | `true`, `false` | No | Add the OCI label `org.opencontainers.image.base.name` with the image that the Dockerfile's last `FROM` names. No digest label is added, because the base image may not be pulled before the build. No label is added when that `FROM` names an earlier stage, `scratch` or a build argument. |
| `container` | — | string | — | — | No. Shown when `command` = `start` or `stop`. | Container name or ID. |

## Outputs

| Output | Description |
|---|---|
| `DockerOutput` | Path of the file that holds the docker command's output, with secrets masked. The file is under `$(Agent.TempDirectory)`. `buildAndPush` gives two paths on separate lines, one for the build and one for all its pushes. Read it as `$(<stepName>.DockerOutput)`. `login` and `logout` run no command and set no output. |

## Behaviour

The full image name is the registry host from `containerRegistry` followed by `repository`.

| `command` | What the task does |
|---|---|
| `login` | Writes the connection's credentials into the job's docker config, so the later steps of the job are logged in to its registry. No `docker login` runs, and the password never appears on a command line. |
| `logout` | Removes the connection's registry from the job's docker config. |
| `build` | Runs `docker build` with `Dockerfile`, one `-t` per tag, the OCI labels chosen by `addPipelineData` and `addBaseImageData`, `arguments`, and `buildContext` last. |
| `push` | Runs `docker push` for each tag, with `arguments` before the image name. |
| `buildAndPush` | Builds as above, without `arguments`, then pushes every tag. |
| `start` | Runs `docker start <container>`. |
| `stop` | Runs `docker stop <container>`. |

1. The agent expands `$(var)` macros in the inputs.
2. Every docker command of the job runs with `DOCKER_CONFIG` set to a folder of its own under
   `$(Agent.TempDirectory)`. The task also puts `DOCKER_CONFIG` in the environment of the job's
   later steps, so the `docker` commands of later script steps use it too. The `docker` CLI the
   task runs always gets the agent account's own `DOCKER_*` settings: a step's `env:` cannot set
   them, and no variable maps onto a `DOCKER_` name. The folder starts from the agent account's docker config without
   its `auths`, `credsStore` and `credHelpers` entries, so the job sees no login of the host
   and no credential helper sees the job's logins. The host's `contexts` folder is copied in,
   and its `cli-plugins` folder is added to `cliPluginsExtraDirs`, so contexts, proxy settings
   and plugins keep working.
3. With `containerRegistry` set, the task writes the connection's login into that config
   before the command. The login stays for the later steps of the job, until a `logout` step
   removes it or the job ends and the agent deletes its temp folder. It never reaches another
   job on the agent or the host's credential store.
4. The image name is the registry host, then `repository`, then `:` and the tag. `Dockerfile`
   is a path or glob matched under `$(System.DefaultWorkingDirectory)`; the first match in
   path order is used. A `buildContext` of `**` or empty means the Dockerfile's folder.
5. The task runs the command or commands in the table above, in order, and stops at the first
   that fails.
6. Output lines go through the secret masker before they reach the log and the output file.
7. A `Dockerfile` pattern that matches nothing fails the task, as do `push` and
   `buildAndPush` without `repository`, and `start` or `stop` without `container`.
8. Any docker command that exits with a non-zero code fails the task.
9. The task sets `DockerOutput`.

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
          Dockerfile: Dockerfile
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
      Dockerfile: src/OrdersApi/Dockerfile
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

## Migrating

See [task-map](../migration/task-map.md).
