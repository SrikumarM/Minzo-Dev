# GoCli@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Runs a `go` command: `get`, `build`, `test`, or any other subcommand with your own arguments.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Go on the agent's `PATH`. Run `InstallGo@1` first when the agent has none. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `command` | — | pickList | `get` | `get`, `build`, `test`, `custom` | Yes | The `go` subcommand to run. Use `custom` for any other subcommand. |
| `customCommand` | — | string | — | — | When `command` = `custom` | Subcommand to run, for example `vet` or `mod`. |
| `arguments` | — | string | — | — | No | Extra arguments for the subcommand, such as `-v ./...`. |
| `workingDirectory` | — | filePath | — | — | No | Folder the command runs in. When it is empty, the repository root is used. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds `go` on the `PATH`. When it is missing, the task fails.
3. It runs `go <command> <arguments>`, or `go <customCommand> <arguments>`, in
   `workingDirectory`.
4. A non-zero exit code fails the task.

## Examples

Vet, test and build a service:

```yaml
steps:
  - task: InstallGo@1
    inputs:
      version: '1.23'
  - task: GoCli@1
    displayName: Vet
    inputs:
      command: custom
      customCommand: vet
      arguments: ./...
  - task: GoCli@1
    displayName: Test
    inputs:
      command: test
      arguments: -race ./...
  - task: GoCli@1
    displayName: Build
    inputs:
      command: build
      arguments: -o $(Build.ArtifactStagingDirectory)/orders ./cmd/orders
```

## Migrating

See [task-map](../migration/task-map.md).
