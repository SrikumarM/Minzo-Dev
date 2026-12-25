# SshFileCopy@1

> Status: implemented after v1, in batch Gated (ADR 0028). The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Copies files that match glob patterns from the agent to a folder on a remote machine, over SSH.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents. The target runs an SSH server with SFTP. |
| Requirements | The OpenSSH client, `ssh` and `sftp`, on the step's `PATH`. A connection with a passphrase or a password needs OpenSSH 8.4 or later, and on Windows Git for Windows' OpenSSH first on the `PATH` (TD-204). Every run that matches a file runs a shell command on the target, to clean it, list it or read its checksums: a POSIX shell, or Windows PowerShell with `isWindowsOnTarget: true`. The checksums need `sha256sum` on a POSIX target; without it, or on an account limited to SFTP, every file is uploaded. |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `sshEndpoint` | — | connection:ssh | — | An `ssh` connection, URL `ssh://host[:port]` | Yes | SSH connection to the target: host, port (22 when the URL has none), user name, and a private key with its optional passphrase, or a password, with optional `knownHosts` lines that pin the host key. |
| `sourceFolder` | — | filePath | — | — | No | Local folder that `contents` is matched in. Empty means `$(System.DefaultWorkingDirectory)`. |
| `contents` | — | multiLine | `**` | — | Yes | minimatch patterns, one per line, relative to `sourceFolder`. A line that starts with `!` excludes. Wildcards match names that start with `.` too. |
| `targetFolder` | — | string | — | — | No | Folder on the target that receives the files, for example `/srv/app`. Empty, or a leading `~`, stands for the remote user's home folder. |
| `isWindowsOnTarget` | — | boolean | `false` | — | No | Set to `true` when the target runs Windows, so remote paths and the clean step follow Windows rules. |
| `cleanTargetFolder` | — | boolean | `false` | — | No | Delete everything in `targetFolder` before the copy. |
| `cleanHiddenFilesInTarget` | — | boolean | `false` | — | No. Shown when `cleanTargetFolder` = `true` | During the clean, delete hidden files too. |
| `readyTimeout` | — | string | `20000` | Whole milliseconds above 0 | Yes | Milliseconds to wait for the connection and the SSH handshake, rounded up to whole seconds. |
| `overwrite` | — | boolean | `true` | — | No | Replace files that already exist under `targetFolder`. When `false`, such a file is left as it is. |
| `failOnEmptySource` | — | boolean | `false` | — | No | Fail the task when no file matches `contents`. |
| `flattenFolders` | — | boolean | `false` | — | No | Copy every file straight into `targetFolder`, dropping its relative folder path. |
| `concurrentUploads` | — | string | `10` | — | No | Accepted and ignored: the files go up one after another (TD-205). |
| `delayBetweenUploads` | — | string | `50` | — | No | Accepted and ignored, as `concurrentUploads`. |

## Outputs

| Output | Description |
|---|---|
| `changed` | *Extension.* `true` when the task uploaded a file, otherwise `false`. Read it as `$(<stepName>.changed)`. |

## Behaviour

The agent drives the OpenSSH client on the step's `PATH` the way
[SshCommand@1](SshCommand.md#behaviour) does: no agent user ssh config, keys or ssh-agent, a
`known_hosts` file of the step's own (pinned with the connection's `knownHosts`, otherwise the
host key is trusted with a warning), the key in a file readable by the agent's user only, and a
passphrase or password only through an askpass script. The step's files are removed when it
ends.

1. The compiler rejects the pipeline unless `MZ_ALLOW_REMOTE_LOGIN_TASKS` is `true`, and the
   scheduler checks the setting again when the job starts.
2. Match `contents` against the files under `sourceFolder`. Lines that start with `!` remove
   files from the match. When no file matches, the task fails with `failOnEmptySource: true`
   and otherwise succeeds without copying. With `flattenFolders: true`, two files with the same
   name fail the task before anything is copied.
3. Connect to the target with `sshEndpoint`. A connection or handshake that takes longer than
   `readyTimeout` milliseconds fails the task.
4. With `cleanTargetFolder: true`, delete the contents of `targetFolder` with one `ssh` command:
   `find <folder> -mindepth 1 -maxdepth 1 ! -name '.*' -exec rm -rf -- {} +`, or, with
   `isWindowsOnTarget: true`, a Windows PowerShell script sent as `-EncodedCommand`, so the
   remote shell reads none of it, that deletes each item and, in a real folder, its content
   first. On Windows a junction or symbolic link is deleted itself, never what it points to. Hidden
   items (names that start with `.`; on Windows, hidden and system items) are deleted only with
   `cleanHiddenFilesInTarget: true`. A folder that does not exist is nothing to clean. The task
   refuses to clean the home folder, `/`, a drive root, or a folder with an empty, `.` or `..`
   part.
5. With `overwrite: false` and no clean, one `ssh` command lists the files already under
   `targetFolder`. Matched files that exist there are skipped, with a log line each.
   With `overwrite: true` and no clean, `ssh` commands read the SHA-256 of each matched file's
   target path, with `sha256sum` reading the file on its input, or, with
   `isWindowsOnTarget: true`, `Get-FileHash` in a script sent as `-EncodedCommand`. File names
   are quoted for the remote shell and go in batches, so each command line stays short. A file
   whose target has the same SHA-256 is skipped, with a log line. A file that is missing on the
   target, or that the target cannot hash (for example without `sha256sum`), is uploaded.
6. Create the remote folders and upload the files in one `sftp` batch: a `-mkdir` for each
   folder, parents first, where a folder that exists is not an error, then a `put` for each
   file.
   - Each file keeps its path relative to `sourceFolder`, unless `flattenFolders: true`.
   - The files go up one after another in that one session.
   - A log line counts the files uploaded, the files skipped for their same content and the
     files skipped because `overwrite` is `false`.
7. The task fails when any upload fails. The connection's key, passphrase and password are
   masked in the log.

Differences from the reference behaviour:

- `concurrentUploads` and `delayBetweenUploads` are ignored: one `sftp` session uploads the
  files one after another (TD-205).
- With `overwrite: false`, an existing file is left as it is and logged. It does not fail the
  task.
- A Windows target is cleaned and listed with Windows PowerShell, which the Windows OpenSSH
  server can start from `cmd.exe` or PowerShell.

## Examples

Copy a built site to a web server that has no agent:

```yaml
steps:
  - task: SshFileCopy@1
    inputs:
      sshEndpoint: web01-ssh
      sourceFolder: $(Pipeline.Workspace)/drop/site
      contents: |
        **
        !**/*.map
      targetFolder: /var/www/site
      cleanTargetFolder: true
      readyTimeout: '20000'
```

## Migrating

See [task-map](../migration/task-map.md).
