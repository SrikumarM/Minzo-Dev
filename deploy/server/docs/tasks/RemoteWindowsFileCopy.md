# RemoteWindowsFileCopy@1

> Status: implemented after v1, in batch Gated (ADR 0028). The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Copies a file or folder from the agent to a folder on a list of remote Windows machines, over
SMB with `robocopy`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents only, with Windows PowerShell 5.1 and `robocopy`. Other agents fail the task. The targets share the destination drive or folder over SMB. |
| Automatic demands | `Agent.OS -equals Windows`. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SourcePath` | — | filePath | — | — | Yes | Local file or folder to copy, relative to `System.DefaultWorkingDirectory` unless absolute. |
| `winrmEndpoint` | — | connection:winrm | — | — | No | *Extension.* A `winrm` connection ([../api/rest.md](../api/rest.md#apiconnections)) that gives the one target machine and the admin account. Not with `MachineNames`, `AdminUserName` or `AdminPassword`, which it replaces. |
| `MachineNames` | — | multiLine | — | — | When `winrmEndpoint` is empty | Target machines, comma-separated or one per line, as host names or IP addresses. A variable that holds the list also works. |
| `AdminUserName` | — | string | — | — | When `winrmEndpoint` is empty | Admin account on the targets, as `domain\user` or `.\user`. |
| `AdminPassword` | — | string | — | — | When `winrmEndpoint` is empty | Password of that account. Pass it as a secret variable, or better, use a `winrm` connection in `winrmEndpoint`, whose password stays sealed in the server. |
| `TargetPath` | — | string | — | — | Yes | Folder on each target, as a drive path such as `D:\sites\app` or a share path such as `\\host\d$\sites\app`. |
| `CleanTargetBeforeCopy` | — | boolean | `false` | — | No | Delete everything in `TargetPath` before the copy. |
| `CopyFilesInParallel` | — | boolean | `true` | — | No | Copy to all targets at once. Otherwise one target at a time. |
| `AdditionalArguments` | — | string | — | — | No | Extra `robocopy` arguments, such as `/XF *.pdb`. |

## Outputs

| Output | Description |
|---|---|
| `changed` | *Extension.* `true` when a machine's job deleted or copied anything: a clean that found items, a `robocopy` exit code with bit 1 (files copied), or bit 2 (extra files) with `/MIR` or `/PURGE` in `AdditionalArguments`. Otherwise `false`. Read it as `$(<stepName>.changed)`. |

## Behaviour

1. The compiler rejects the pipeline unless `MZ_ALLOW_REMOTE_LOGIN_TASKS` is `true`, and the
   scheduler checks the setting again when the job starts. On an agent that is not Windows, the
   task fails.
2. The agent checks that `SourcePath` exists, then writes one Windows PowerShell script into
   `$(Agent.TempDirectory)` and runs it with `powershell.exe`. `AdminPassword` reaches that
   process only as the environment variable `REMOTE_TASK_PASSWORD`; it is never in the script file
   or on a command line, and the masker hides it in the log.
3. For each machine in `MachineNames`, a background job builds the credential from that variable
   with `ConvertTo-SecureString` and connects to the share behind `TargetPath` with
   `New-PSDrive -Credential`. A drive path such as `D:\sites` maps to the admin share
   `\\<machine>\D$` and the folder `\\<machine>\D$\sites`. A share path is used as written, for
   every machine, and its `\\host\share` part is the share connected to. Any other path, such as
   `$env:windir\app`, fails the task (TD-207).
4. With `CleanTargetBeforeCopy: true`, it deletes everything in the target folder, when it exists.
   A junction or symbolic link in it is deleted itself; what it points to is left alone.
5. It copies with `robocopy <source folder> <target folder> /E /NP /R:3 /W:5
   <AdditionalArguments>` for a folder, or `robocopy <file's folder> <target folder> <file name>
   /NP /R:3 /W:5 <AdditionalArguments>` for a file. `robocopy` creates the target folder. With
   `CopyFilesInParallel: true`, all machines copy at the same time; otherwise one after another,
   and the first machine that fails stops the task before the next one starts. Each line of
   `robocopy`'s output is prefixed with `[<machine>]` in the log.
   - `robocopy` already skips a file whose size and modification time match. Without a clean,
     and without `/MIR` or `/PURGE` in `AdditionalArguments` (which could delete a target file
     left out that way), before `robocopy` runs, each source file whose target has the same size but another
     modification time is compared by SHA-256 (`Get-FileHash`, which reads the target over the
     share). A file of the same content is passed to `robocopy /XF` by its full path, so it is
     left as it is, and the log says how many were skipped. A file that cannot be hashed is
     copied. Past 20,000 characters of such paths the files are copied again, as `robocopy`'s
     command line is limited to 32K characters.
   - `robocopy`'s summary counts the files copied and skipped.
6. A `robocopy` exit code of 8 or more fails that machine. The task fails when any machine fails,
   and the log ends with the failed machines' names. The connection to each share is removed
   afterwards, also after a failure.
7. With `winrmEndpoint`, the connection replaces `MachineNames`, `AdminUserName` and
   `AdminPassword`; a step that sets one of them as well fails before anything runs. The target
   is the connection's host, and its username and password reach PowerShell only as
   `REMOTE_TASK_USER` and `REMOTE_TASK_PASSWORD`. The copy goes over SMB, which uses none of the
   connection's WinRM settings: its authentication and HTTPS choice do not apply. When the
   connection pins a certificate, the agent first connects over TLS to the host's WinRM port (the
   URL's port, or 5986) and copies only when the certificate there has the pinned thumbprint, so
   a host name that leads to another machine fails the step before the password is sent. SMB
   itself checks no certificate, so this is a check of the name, made just before the copy, not
   a check of the SMB connection.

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
