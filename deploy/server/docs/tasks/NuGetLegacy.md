# NuGetLegacy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `NuGetCli@1` instead.

## Purpose

Runs one `nuget.exe` command, such as `restore`, `pack` or `push`, with free-form arguments.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `command` | — | string | — | `restore`, `pack`, `push`, `custom` (not enforced) | Yes | NuGet command to run. `custom` takes the whole command from `arguments`. |
| `arguments` | — | string | — | — | No | Arguments passed to `nuget.exe` after the command. |

## Outputs

None.

## Behaviour

1. Run `nuget <command> <arguments>`. With `command: custom`, run `nuget <arguments>`.
2. Feed credentials: none are added. Run `NuGetFeedAuth@1` first when a private feed needs
   them.
3. A non-zero exit code from `nuget.exe` fails the task.

## Examples

```yaml
steps:
  - task: NuGetLegacy@1
    inputs:
      command: restore
      arguments: src/Legacy.sln -NonInteractive
```

## Migrating

See [task-map](../migration/task-map.md).
