# FtpTransfer@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Uploads files that match patterns to an FTP server, over plain FTP or FTPS.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | `curl` on the step's `PATH`, which is the FTP client. Without it, the task fails. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `credentialsOption` | `credsType` | pickList | `serviceEndpoint` | `serviceEndpoint`, `inputs` | Yes | `serviceEndpoint`: take the server and credentials from a connection. `inputs`: give them as inputs. |
| `serverEndpoint` | — | connection:generic | — | A `generic` connection whose URL is `ftp://…` or `ftps://…` | When `credentialsOption` = `serviceEndpoint` | Connection to the FTP server. |
| `serverUrl` | — | string | — | `ftp://…` or `ftps://…` | When `credentialsOption` = `inputs` | Address of the FTP server. |
| `username` | — | string | — | — | When `credentialsOption` = `inputs` | User name for the FTP login. |
| `password` | — | string | — | — | When `credentialsOption` = `inputs` | Password for the FTP login. Pass it from a secret variable. |
| `implicitFTPS` | — | boolean | `false` | `true`, `false` | No | Open the connection with TLS from the first byte (implicit FTPS), instead of upgrading a plain connection. |
| `rootDirectory` | `rootFolder` | filePath | — | — | Yes | Local folder the patterns are matched against. |
| `filePatterns` | — | multiLine | `**` | minimatch patterns, one per line | Yes | Files to upload. |
| `remoteDirectory` | `remotePath` | string | `/upload/$(Build.BuildId)/` | — | Yes | Folder on the server that receives the files. |
| `enableUtf8` | — | boolean | `false` | `true`, `false` | No | Send `OPTS UTF8 ON` after login. A server that refuses it does not fail the task. |
| `clean` | — | boolean | `false` | `true`, `false` | No | Delete the remote folder, with everything in it, before the upload. |
| `cleanContents` | — | boolean | `false` | `true`, `false` | No. Shown when `clean` = `false` | Empty the remote folder before the upload, but keep the folder. Slower than `clean`. |
| `preservePaths` | — | boolean | `false` | `true`, `false` | No | Recreate each file's folder path, relative to `rootDirectory`, under the remote folder. When `false`, every file goes straight into the remote folder. |
| `trustSSL` | — | boolean | `false` | `true`, `false` | No | Accept the server's TLS certificate even when it is self-signed or does not validate. |
| `customCmds` | — | multiLine | — | Raw FTP commands, one per line | No | Commands sent to the server right after login. |

## Outputs

None. The task cannot set variables.

## Behaviour

The agent runs `curl` for the FTP work, one FTP session per `curl` run. The user name and
password reach `curl` only through a temporary config file in `Agent.TempDirectory`, readable by
the agent's user only, given with `-K` and deleted when `curl` ends; the logged command lines
name only that file. A connection must hold a user name and password: one with a token fails
the task.

1. The agent matches `filePatterns` under `rootDirectory`. No match fails the task.
2. The agent connects:
   - `ftps://`: TLS is required (`--ssl-reqd`). A server without FTPS fails the task.
   - `ftp://`: the agent upgrades to TLS when the server offers it (`--ssl`), and uses plain
     FTP otherwise.
   - `implicitFTPS: true`: TLS from the start (`curl`'s `ftps://`).
   - `trustSSL: true` skips certificate validation (`--insecure`).
3. With `enableUtf8: true`, every session sends `OPTS UTF8 ON` right after login. A server that
   refuses it, as one that always uses UTF-8 may, does not fail the task. When `customCmds` is
   set, or a clean is asked for, a first session sends each line of `customCmds` after login.
   No later session sends `customCmds`, so a command that changes only its own session, such
   as `TYPE`, does not reach the upload.
4. `clean: true` deletes the remote folder. Otherwise `cleanContents: true` empties it. The
   agent reads the folder tree with `MLSD`, so the server must support it, then sends `DELE`
   for each file and `RMD` for each folder, deepest first, in one session. A remote folder that
   does not exist yet is nothing to clean. When the server refuses to open the folder, the
   agent lists its parent: the folder counts as missing only when the parent does not list it,
   and a folder the user may not open fails the task. The task refuses to clean a
   `remoteDirectory` that is `/` or the login folder, or that has an empty, `.` or `..` part,
   such as `/sites//` from an empty variable, because the clean would reach the folder above.
5. The agent uploads each matched file in one session and creates the remote folders it needs
   (`--ftp-create-dirs`). The first file that cannot be uploaded ends the session
   (`--fail-early`) and fails the task. A `remoteDirectory` that starts with `/` is absolute; otherwise it is
   relative to the login folder. With `preservePaths: false`, two matched files with the same
   name would overwrite each other: the task fails before it uploads anything and names both
   files.
6. The task fails on a login error, on a failed command or clean, or on a file that cannot be
   uploaded.

## Examples

Upload a static site through a connection:

```yaml
steps:
  - task: FtpTransfer@1
    inputs:
      serverEndpoint: web-ftp
      rootDirectory: $(Build.ArtifactStagingDirectory)/site
      filePatterns: '**'
      remoteDirectory: /htdocs/
      preservePaths: true
      cleanContents: true
```

Upload with credentials from secret variables, over implicit FTPS:

```yaml
steps:
  - task: FtpTransfer@1
    inputs:
      credsType: inputs
      serverUrl: ftps://ftp.partner.example
      username: $(FtpUser)
      password: $(FtpPassword)
      implicitFTPS: true
      rootFolder: out
      filePatterns: '*.csv'
      remotePath: /inbound/$(Build.BuildNumber)/
```

## Migrating

See [task-map](../migration/task-map.md).
