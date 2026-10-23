# RemoteWindowsFileCopy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `allowRemoteLoginTasks`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin enables `allowRemoteLoginTasks`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Copies a file or folder from the agent to a folder on a list of remote Windows machines, over
SMB with `robocopy`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. The targets share the destination drive or folder over SMB. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `allowRemoteLoginTasks` must be on. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SourcePath` | — | filePath | — | — | Yes | Local file or folder to copy. |
| `MachineNames` | — | multiLine | — | — | Yes | Target machines, comma-separated, as host names or IP addresses. A variable that holds the list also works. |
| `AdminUserName` | — | string | — | — | Yes | Admin account on the targets, as `domain\user` or `.\user`. |
| `AdminPassword` | — | string | — | — | Yes | Password of that account. Pass it as a secret variable. |
| `TargetPath` | — | string | — | — | Yes | Folder on each target, as a local path such as `D:\sites\app` or a share such as `\\host\d$\sites\app`. |
| `CleanTargetBeforeCopy` | — | boolean | `false` | — | No | Delete everything in `TargetPath` before the copy. |
| `CopyFilesInParallel` | — | boolean | `true` | — | No | Copy to all targets at once. Otherwise one target at a time. |
| `AdditionalArguments` | — | string | — | — | No | Extra `robocopy` arguments, such as `/XF *.pdb`. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline when `allowRemoteLoginTasks` is off.
2. For each machine in `MachineNames`, connect to the share behind `TargetPath` with
   `AdminUserName` and `AdminPassword`. A local path such as `D:\sites` maps to the admin share
   `\\host\D$\sites`.
3. With `CleanTargetBeforeCopy: true`, empty the target folder.
4. Copy `SourcePath` with `robocopy`, adding `AdditionalArguments`. Machines are copied to at
   the same time with `CopyFilesInParallel: true`.
5. A `robocopy` exit code of 8 or more fails that machine. The task fails when any machine
   fails. The connection to each share is removed afterwards.

## Examples

```yaml
steps:
  - task: RemoteWindowsFileCopy@1
    inputs:
      SourcePath: $(Pipeline.Workspace)/drop/site
      MachineNames: web01.example.internal,web02.example.internal
      AdminUserName: EXAMPLE\deploy
      AdminPassword: $(DeployPassword)
      TargetPath: D:\sites\orders
      CleanTargetBeforeCopy: true
```

## Migrating

See [task-map](../migration/task-map.md).
