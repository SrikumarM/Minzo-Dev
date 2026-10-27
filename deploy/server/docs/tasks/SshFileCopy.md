# SshFileCopy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `allowRemoteLoginTasks`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin enables `allowRemoteLoginTasks`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Copies files that match glob patterns from the agent to a folder on a remote machine, over SSH.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents. The target runs an SSH server with SFTP. |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `allowRemoteLoginTasks` must be on. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `sshEndpoint` | — | connection:ssh | — | — | Yes | SSH connection to the target: host, port, user name, and a private key with its passphrase (or a password). |
| `sourceFolder` | — | filePath | — | — | No | Local folder that `contents` is matched in. Empty means `$(System.DefaultWorkingDirectory)`. |
| `contents` | — | multiLine | `**` | — | Yes | minimatch patterns, one per line, relative to `sourceFolder`. A line that starts with `!` excludes. |
| `targetFolder` | — | string | — | — | No | Folder on the target that receives the files, for example `/srv/app`. A leading `~` stands for the remote user's home folder. |
| `isWindowsOnTarget` | — | boolean | `false` | — | No | Set to `true` when the target runs Windows, so remote paths and the clean step follow Windows rules. |
| `cleanTargetFolder` | — | boolean | `false` | — | No | Delete everything in `targetFolder` before the copy. |
| `cleanHiddenFilesInTarget` | — | boolean | `false` | — | No. Shown when `cleanTargetFolder` = `true` | During the clean, delete hidden files too. |
| `readyTimeout` | — | string | `20000` | — | Yes | Milliseconds to wait for the SSH handshake to finish. |
| `overwrite` | — | boolean | `true` | — | No | Replace files that already exist under `targetFolder`. |
| `failOnEmptySource` | — | boolean | `false` | — | No | Fail the task when no file matches `contents`. |
| `flattenFolders` | — | boolean | `false` | — | No | Copy every file straight into `targetFolder`, dropping its relative folder path. |
| `concurrentUploads` | — | string | `10` | — | No | Highest number of uploads running at the same time. |
| `delayBetweenUploads` | — | string | `50` | — | No | Milliseconds between queueing one upload and the next. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline when `allowRemoteLoginTasks` is off.
2. Match `contents` against the files under `sourceFolder`. Lines that start with `!` remove
   files from the match. When no file matches, the task fails with `failOnEmptySource: true`
   and otherwise succeeds without copying.
3. Connect to the target with `sshEndpoint`. A handshake that takes longer than `readyTimeout`
   milliseconds fails the task.
4. With `cleanTargetFolder: true`, delete the contents of `targetFolder`. Hidden files are
   deleted only with `cleanHiddenFilesInTarget: true`.
5. Create the remote folders and upload the files:
   - Up to `concurrentUploads` uploads run at once, started `delayBetweenUploads` milliseconds
     apart.
   - Each file keeps its path relative to `sourceFolder`, unless `flattenFolders: true`.
   - A file that already exists is replaced only with `overwrite: true`. Otherwise it is left
     as it is (TBD: or a failure).
6. The task fails when any upload fails. The connection's key and password are masked in the
   log.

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
