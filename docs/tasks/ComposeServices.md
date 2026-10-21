# ComposeServices@1

> Status: design specification (Phase A). Not implemented yet.

> Tier: T1. Implemented in v1.

## Purpose

Wraps Docker Compose v2 (`docker compose`) to build, push, run, lock and combine
multi-container applications described in compose files, or to run any other compose command.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Any agent with the docker CLI, the Compose v2 plugin and a reachable docker engine. The examples use Linux agents. |
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

The task uses Compose v2 by default. The older standalone compose binary is used only when
`dockerComposePath` points at it.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `containerregistrytype` | — | pickList | `Cloud Container Registry` | `Cloud Container Registry`, `Container Registry` | Yes | Kind of registry: the cloud provider's registry, through a cloud connection, or any registry, through a registry connection. |
| `dockerRegistryEndpoint` | — | connection:registry | — | — | No. Shown when `containerregistrytype` = `Container Registry`. | Registry connection to log in with. Needed for actions that talk to a registry. |
| `cloudConnection` | `cloudConnectionEndpoint` | connection:cloud | — | — | No. Shown when `containerregistrytype` = `Cloud Container Registry`. | Cloud connection for the account that holds the provider's registry. |
| `cloudContainerRegistry` | — | string | — | — | No. Shown when `containerregistrytype` = `Cloud Container Registry`. | Provider registry to log in to. |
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
| `DockerComposeOutput` | Path of the file that holds the compose command's output. Some actions give several paths, one per line: `Run a specific service` (run and down), `Push services` (one per image), `Build services` (the build and each tag), `Write service image digests` (one per image pulled). Read it as `$(<stepName>.DockerComposeOutput)`. |

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. Find `dockerComposeFile`. When it is missing, the step is skipped with
   `nopIfNoDockerComposeFile: true` and fails otherwise. Add each of
   `additionalDockerComposeFiles` after it.
3. Log in to the registry with `docker login --password-stdin`:
   - `Container Registry` uses `dockerRegistryEndpoint`, when it is set.
   - `Cloud Container Registry` gets its login from the cloud connection's provider adapter.
     Provider adapters are backlog. Until they exist, a step that sets `cloudConnection`
     fails.
4. Set the variables from `dockerComposeFileArgs` in the command's environment.
5. Run `docker compose -p <projectName> -f <file> [-f <file> ...]` in
   `currentWorkingDirectory`, against `dockerHostEndpoint` when it is set:

   | `action` | Compose call |
   |---|---|
   | `Build services` | `build`, then tags each image with `additionalImageTags`, the source tags and `latest` as chosen. |
   | `Push services` | `push` for each image and tag. |
   | `Run services` | `up`, building first when `buildImages: true`. Adds `-d` when `detached: true`, and `--abort-on-container-exit` when `detached: false` and `abortOnContainerExit: true`. |
   | `Run a specific service` | `run` for `serviceName`, with the container name, ports, working folder, entry point and command given. Adds `-d` when `detached: true`. |
   | `Lock services` | Writes `outputDockerComposeFile`, with each image tag replaced by its digest. |
   | `Write service image digests` | Pulls each image and writes its digest to `imageDigestComposeFile`. |
   | `Combine configuration` | Merges the files into `outputDockerComposeFile`. |
   | `Run a Docker Compose command` | Runs `dockerComposeCommand`. |

   `arguments` is added to the actions that accept it. Its exact position on the command line
   (before or after `serviceName`): TBD.
6. Output lines go through the secret masker before they reach the log.
7. A non-zero exit code fails the task.
8. The task sets `DockerComposeOutput`.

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
      dockerComposeFile: deploy/docker-compose.yml
      action: Run a specific service
      serviceName: migrate
      detached: false
```

## Migrating

See [task-map](../migration/task-map.md).
