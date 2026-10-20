# DockerCompose@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Wraps Docker Compose v2 (`docker compose`) to build, push, start, stop and run multi-container
applications described in compose files.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Any agent with the docker CLI, the Compose v2 plugin and a reachable docker engine. The examples use Linux agents. |
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

The task uses Compose v2 only. The older standalone compose binary is not used.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `containerRegistry` | connection:registry | TBD | A registry service connection | No | Registry to log in to before the action. |
| `dockerComposeFile` | filePath | `**/docker-compose.yml` | A path or glob | No | Main compose file. Which file wins when the glob matches several: TBD. |
| `additionalDockerComposeFiles` | multiLine | TBD | One path per line | No | More compose files layered on top of the main one, in order. |
| `dockerComposeFileArgs` | multiLine | TBD | `NAME=value`, one per line | No | Environment variables for variable interpolation in the compose files. |
| `projectName` | string | `$(Build.Repository.Name)` | — | No | Compose project name. |
| `action` | pickList | TBD | `build`, `push`, `up`, `down`, `run`, `config`, `custom` | TBD | Compose command to run. |
| `serviceName` | string | — | — | When `action: run` | Service to run. |
| `detached` | boolean | `true` | `true`, `false` | No | Start containers in the background for `up`. Whether it also applies to `run`: TBD. |
| `arguments` | string | TBD | — | TBD | Extra arguments for the action. For `action: custom`, the compose command itself and its arguments. |
| `workingDirectory` | filePath | TBD | — | No | Directory the command runs in. |

## Outputs

| Output | Description |
|---|---|
| `dockerComposeOutput` | Output of the compose command. Whether this is the text itself or the path of a file that holds it: TBD. Read it as `$(<stepName>.dockerComposeOutput)`. |

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. Find `dockerComposeFile`. Add each of `additionalDockerComposeFiles` after it.
3. When `containerRegistry` is set, log in with `docker login --password-stdin`.
4. Set the variables from `dockerComposeFileArgs` in the command's environment.
5. Run `docker compose -p <projectName> -f <file> [-f <file> ...] <action> ...`:
   - `up` adds `-d` when `detached: true`.
   - `run` targets `serviceName`.
   - `custom` runs the command given in `arguments`.
   - `arguments` is added to the other actions. Its exact position on the command line
     (before or after `serviceName`): TBD.
6. Output lines go through the secret masker before they reach the log.
7. A non-zero exit code fails the task.
8. The task sets `dockerComposeOutput`.

## Examples

Start dependencies for integration tests, then tear them down:

```yaml
steps:
  - task: DockerCompose@1
    displayName: Start test stack
    inputs:
      dockerComposeFile: test/docker-compose.yml
      projectName: orders-it-$(Build.BuildId)
      action: up
  - script: dotnet test test/Orders.IntegrationTests
  - task: DockerCompose@1
    displayName: Stop test stack
    condition: always()
    inputs:
      dockerComposeFile: test/docker-compose.yml
      projectName: orders-it-$(Build.BuildId)
      action: down
      arguments: --volumes
```

Build and push every service image to the internal registry:

```yaml
steps:
  - task: DockerCompose@1
    displayName: Build images
    inputs:
      containerRegistry: internal-registry
      dockerComposeFile: docker-compose.yml
      additionalDockerComposeFiles: |
        docker-compose.release.yml
      dockerComposeFileArgs: |
        TAG=$(Build.BuildNumber)
      action: build
  - task: DockerCompose@1
    displayName: Push images
    inputs:
      containerRegistry: internal-registry
      dockerComposeFile: docker-compose.yml
      additionalDockerComposeFiles: |
        docker-compose.release.yml
      dockerComposeFileArgs: |
        TAG=$(Build.BuildNumber)
      action: push
```

Run a one-off database migration service:

```yaml
steps:
  - task: DockerCompose@1
    inputs:
      dockerComposeFile: deploy/docker-compose.yml
      action: run
      serviceName: migrate
      arguments: --rm
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
