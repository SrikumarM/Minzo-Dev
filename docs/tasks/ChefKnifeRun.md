# ChefKnifeRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use a `script` step that runs `knife` instead.

## Purpose

Runs a PowerShell script that calls `knife` against a Chef server. The task prepares the knife
configuration from a connection, so the script does not handle the client key itself.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. Linux agents with `pwsh`: TBD. |
| Requirements | `knife` (from Chef Workstation) on the agent. Capability name: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `ConnectedServiceName` | — | connection:generic | — | — | Yes | Connection to the Chef server. The task builds a temporary knife configuration from it. |
| `ScriptPath` | — | filePath | — | — | Yes | PowerShell script that calls knife. Give a full path, or a path relative to the default working directory. |
| `ScriptArguments` | — | string | — | — | No | Arguments for the script, positional or named. |

## Outputs

None.

## Behaviour

1. Write a temporary knife configuration and client key from `ConnectedServiceName`, and point
   knife at it for the length of the step.
2. Run `ScriptPath` with `ScriptArguments` in PowerShell, from the default working directory.
3. A non-zero exit code, or a terminating error in the script, fails the task.
4. The temporary configuration and key are deleted in every case.

## Examples

List the nodes of an environment from a repo script:

```yaml
steps:
  - task: ChefKnifeRun@1
    inputs:
      ConnectedServiceName: chef-prod
      ScriptPath: scripts/chef/list-nodes.ps1
      ScriptArguments: -Environment production
```

## Migrating

See [task-map](../migration/task-map.md).
