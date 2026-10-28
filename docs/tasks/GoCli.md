# GoCli@1

> Status: implemented after v1, in the third Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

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
| `customCommand` | — | string | — | — | When `command` = `custom` | Subcommand to run, for example `vet` or `mod tidy`. Words are split at spaces. |
| `arguments` | — | string | — | — | No | Extra arguments for the subcommand, such as `-v ./...`. |
| `workingDirectory` | — | filePath | — | — | No | Folder the command runs in, relative to `$(System.DefaultWorkingDirectory)`. When it is empty, the repository root (`$(Build.SourcesDirectory)`) is used. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds `go` on the step's `PATH`, which includes the folders earlier steps such as
   `InstallGo@1` prepended. When it is missing, the task fails.
3. It runs `go <command> <arguments>`, or `go <customCommand> <arguments>`, in
   `workingDirectory`. `arguments` is split into words at spaces; quote a word with `'` or `"`
   to keep its spaces.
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
