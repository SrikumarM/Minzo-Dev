# ComposeServices@1

> Status: implemented in milestone M12. The cloud registry inputs are compile errors until cloud
> provider adapters exist (backlog).

> Tier: T1. Implemented in v1.

## Purpose

Wraps Docker Compose v2 (`docker compose`) to build, push, run, lock and combine
multi-container applications described in compose files, or to run any other compose command.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Any agent with the docker CLI, the Compose v2 plugin and a reachable docker engine. The examples use Linux agents. |
| Automatic demands | `docker`. The server adds it to every dispatch of a job with this step that any agent of its pool may claim, so the job goes only to agents that report the `docker` capability. A dispatch pinned to one deployment target gets no added demand: a target without docker fails at the step instead of waiting. |
| Pool | Agent pools. Not available in `pool: server`. |

The task uses Compose v2 by default. The older standalone compose binary is used only when
`dockerComposePath` points at it.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `containerregistrytype` | — | pickList | `Cloud Container Registry` | `Cloud Container Registry`, `Container Registry` | Yes | Kind of registry: the cloud provider's registry, through a cloud connection, or any registry, through a registry connection. |
| `dockerRegistryEndpoint` | — | connection:registry | — | — | No. Shown when `containerregistrytype` = `Container Registry`. | Registry connection to log in with. Needed for actions that talk to a registry. |
| `cloudConnection` | `cloudConnectionEndpoint` | connection:cloud | — | — | No. Shown when `containerregistrytype` = `Cloud Container Registry`. | Cloud connection for the account that holds the provider's registry. Not supported until cloud provider adapters exist: setting it is a compile error. |
| `cloudContainerRegistry` | — | string | — | — | No. Shown when `containerregistrytype` = `Cloud Container Registry`. | Provider registry to log in to. Not supported until cloud provider adapters exist: setting it is a compile error. |
| `dockerComposeFile` | — | filePath | `**/docker-compose.yml` | — | Yes | Main compose file, as a path or glob. When the glob matches several files, the first match is used. |
| `additionalDockerComposeFiles` | — | multiLine | — | — | No | More compose files layered on top of the main one, in order, one per line. Relative paths start from the main file's folder. A missing file is skipped unless `requireAdditionalDockerComposeFiles` is `true`. |
| `dockerComposeFileArgs` | — | multiLine | — | — | No | Environment variables for the compose command, as `NAME=value`, one per line. |
| `projectName` | — | string | `$(Build.Repository.Name)` | — | No | Compose project name, used to name images and containers. |
| `qualifyImageNames` | — | boolean | `true` | `true`, `false` | No | Prefix built service images with the registry host when they have none. |
| `action` | — | pickList | `Run a Docker Compose command` | `Build services`, `Push services`, `Run services`, `Run a specific service`, `Lock services`, `Write service image digests`, `Combine configuration`, `Run a Docker Compose command` | Yes | Compose action to run. |
| `additionalImageTags` | — | multiLine | — | — | No. Shown when `action` = `Build services` or `Push services`. | More tags for the images built or pushed, one per line. |
| `includeSourceTags` | — | boolean | `false` | `true`, `false` | No. Shown when `action` = `Build services` or `Push services`. | Also tag the images with the git tags of the commit. |
| `includeLatestTag` | — | boolean | `false` | `true`, `false` | No. Shown when `action` = `Build services` or `Push services`. | Also tag the images with `latest`. |
| `buildImages` | — | boolean | `true` | `true`, `false` | No. Shown when `action` = `Run services`. | Build the images before starting the services. |
| `serviceName` | — | string | — | — | When `action` = `Run a specific service` | Service to run. |
| `containerName` | — | string | — | — | No. Shown when `action` = `Run a specific service`. | Name for the service's container. |
| `ports` | — | multiLine | — | — | No. Shown when `action` = `Run a specific service`. | Host-to-container port bindings, as `host:container`, one per line. |
| `workingDirectory` | `workDir` | string | — | — | No. Shown when `action` = `Run a specific service`. | Working folder inside the service's container. |
| `entrypoint` | — | string | — | — | No. Shown when `action` = `Run a specific service`. | Entry point to use instead of the image's own. |
| `containerCommand` | — | string | — | — | No. Shown when `action` = `Run a specific service`. | Command to run in the service's container, for example `python app.py`. |
| `detached` | — | boolean | `true` | `true`, `false` | No. Shown when `action` = `Run services` or `Run a specific service`. | Run the containers in the background. |
| `abortOnContainerExit` | — | boolean | `true` | `true`, `false` | No. Shown when `action` = `Run services` and `detached` = `false`. | Stop every container as soon as one exits. |
| `imageDigestComposeFile` | — | filePath | `$(Build.StagingDirectory)/docker-compose.images.yml` | — | When `action` = `Write service image digests` | Compose file to write, with the full digest of each service's image. |
| `removeBuildOptions` | — | boolean | `false` | `true`, `false` | No. Shown when `action` = `Lock services` or `Combine configuration`. | Drop the `build` sections from the output compose file. |
| `baseResolveDirectory` | — | filePath | — | — | No. Shown when `action` = `Lock services` or `Combine configuration`. | Folder that relative paths in the output compose file are resolved from. |
| `outputDockerComposeFile` | — | filePath | `$(Build.StagingDirectory)/docker-compose.yml` | — | When `action` = `Lock services` or `Combine configuration` | Where to write the resulting compose file. |
| `dockerComposeCommand` | — | string | — | — | When `action` = `Run a Docker Compose command` | Compose command and its arguments, for example `down --volumes`. |
| `arguments` | — | string | — | — | No. Shown when `action` is not `Lock services`, `Combine configuration` or `Write service image digests`. | Extra options for the compose command, for example `--pull --parallel` for a build. |
| `dockerHostEndpoint` | — | connection:generic | — | — | No | Generic connection to a remote docker host. When it is empty, the agent's own engine is used. |
| `nopIfNoDockerComposeFile` | — | boolean | `false` | `true`, `false` | No | Skip the step, without failing, when the main compose file does not exist. |
| `requireAdditionalDockerComposeFiles` | — | boolean | `false` | `true`, `false` | No | Fail when an additional compose file does not exist. |
| `currentWorkingDirectory` | `cwd` | filePath | `$(System.DefaultWorkingDirectory)` | — | No | Folder the compose command runs in. |
| `dockerComposePath` | — | string | — | — | No | Path of a compose executable to use instead of `docker compose`. |

## Outputs

| Output | Description |
|---|---|
| `DockerComposeOutput` | Path of the file that holds the compose command's output, with secrets masked. The file is under `$(Agent.TempDirectory)`. `Build services` with extra tags gives two paths, one per line: the build, then the `docker tag` commands. Every other action gives one path. Read it as `$(<stepName>.DockerComposeOutput)`. |

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. Find `dockerComposeFile` under `$(System.DefaultWorkingDirectory)`; the first match in path
   order is used. When nothing matches, the step succeeds and does nothing with
   `nopIfNoDockerComposeFile: true`, and fails otherwise. Add each of
   `additionalDockerComposeFiles` after it.
3. Log in to the registry. Every command runs with `DOCKER_CONFIG` set to the job's own docker
   config, as in [ContainerImage](ContainerImage.md#behaviour): no host login reaches the job,
   and no `docker login` runs. A step's `env:` cannot set `DOCKER_*` settings for the CLI;
   only `dockerHostEndpoint` changes `DOCKER_HOST`.
   - `Container Registry` writes the login of `dockerRegistryEndpoint`, when it is set, into
     that config. It stays for the later steps of the job.
   - `Cloud Container Registry` gets its login from the cloud connection's provider adapter.
     Provider adapters are backlog. Until they exist, setting `cloudConnection` or
     `cloudContainerRegistry` is a compile error, and the task logs in to no registry.
4. Set the variables from `dockerComposeFileArgs` in the command's process environment, not
   through an env file. A line without `=` fails the task. With `dockerHostEndpoint`, set
   `DOCKER_HOST` to the connection's URL.
5. With a registry and `qualifyImageNames: true`, or with extra tags, run `config` first to
   read the services. A built service image without a registry host gets the registry host
   as a prefix, through one more compose file the task writes.
6. Run `docker compose -f <file> [-f <file> ...] -p <projectName>` in
   `currentWorkingDirectory`, with `--project-directory <baseResolveDirectory>` when that is
   set. The project name is lower-cased and keeps only letters, digits, `_` and `-`.

   | `action` | Compose call |
   |---|---|
   | `Build services` | `build`, then `docker tag` of each built image with `additionalImageTags`, the git tags of the commit and `latest` as chosen. |
   | `Push services` | `push`, then `docker push` of each built image with each extra tag. |
   | `Run services` | `up`, with `--build` when `buildImages: true`. Adds `-d` when `detached: true`, and `--abort-on-container-exit` when `detached: false` and `abortOnContainerExit: true`. |
   | `Run a specific service` | `run -T` for `serviceName`, with the container name, ports, working folder and entry point given, then `containerCommand` after the service name. Adds `-d` when `detached: true`. No `down` follows: add a later step for that. |
   | `Lock services` | `config --resolve-image-digests`, written to `outputDockerComposeFile`, with each image tag pinned to its digest. Needs access to the registry. |
   | `Write service image digests` | `config --resolve-image-digests`, written to `imageDigestComposeFile`. |
   | `Combine configuration` | `config`, written to `outputDockerComposeFile`. |
   | `Run a Docker Compose command` | Runs `dockerComposeCommand`. |

   `arguments` goes after the compose subcommand and its own options, and before `serviceName`
   for `Run a specific service`. With `removeBuildOptions: true`, the written file is JSON,
   which compose reads as YAML, without the services' `build` sections.
7. Output lines go through the secret masker before they reach the log and the output file.
8. A non-zero exit code fails the task, and no later command of the step runs.
9. The task sets `DockerComposeOutput`.

## Examples

Start dependencies for integration tests, then tear them down:

```yaml
steps:
  - task: ComposeServices@1
    displayName: Start test stack
    inputs:
      containerregistrytype: Container Registry
      dockerComposeFile: test/docker-compose.yml
      projectName: orders-it-$(Build.BuildId)
      action: Run services
      buildImages: false
  - script: dotnet test test/Orders.IntegrationTests
  - task: ComposeServices@1
    displayName: Stop test stack
    condition: always()
    inputs:
      containerregistrytype: Container Registry
      dockerComposeFile: test/docker-compose.yml
      projectName: orders-it-$(Build.BuildId)
      action: Run a Docker Compose command
      dockerComposeCommand: down --volumes
```

Build and push every service image to the internal registry:

```yaml
steps:
  - task: ComposeServices@1
    displayName: Build images
    inputs:
      containerregistrytype: Container Registry
      dockerRegistryEndpoint: internal-registry
      dockerComposeFile: docker-compose.yml
      additionalDockerComposeFiles: |
        docker-compose.release.yml
      dockerComposeFileArgs: |
        TAG=$(Build.BuildNumber)
      action: Build services
  - task: ComposeServices@1
    displayName: Push images
    inputs:
      containerregistrytype: Container Registry
      dockerRegistryEndpoint: internal-registry
      dockerComposeFile: docker-compose.yml
      additionalDockerComposeFiles: |
        docker-compose.release.yml
      dockerComposeFileArgs: |
        TAG=$(Build.BuildNumber)
      action: Push services
```

Run a one-off database migration service:

```yaml
steps:
  - task: ComposeServices@1
    inputs:
      containerregistrytype: Container Registry
      dockerComposeFile: deploy/server/docker-compose.yml
      action: Run a specific service
      serviceName: migrate
      detached: false
```

## Migrating

See [task-map](../migration/task-map.md).
