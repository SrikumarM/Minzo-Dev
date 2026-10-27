# FtpTransfer@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

## Purpose

Uploads files that match patterns to an FTP server, over plain FTP or FTPS.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The FTP client is built into the agent. |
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
| `enableUtf8` | — | boolean | `false` | `true`, `false` | No | Send `OPTS UTF8 ON` after login. |
| `clean` | — | boolean | `false` | `true`, `false` | No | Delete the remote folder, with everything in it, before the upload. |
| `cleanContents` | — | boolean | `false` | `true`, `false` | No. Shown when `clean` = `false` | Empty the remote folder before the upload, but keep the folder. Slower than `clean`. |
| `preservePaths` | — | boolean | `false` | `true`, `false` | No | Recreate each file's folder path, relative to `rootDirectory`, under the remote folder. When `false`, every file goes straight into the remote folder. |
| `trustSSL` | — | boolean | `false` | `true`, `false` | No | Accept the server's TLS certificate even when it is self-signed or does not validate. |
| `customCmds` | — | multiLine | — | Raw FTP commands, one per line | No | Commands sent to the server right after login. |

## Outputs

None. The task cannot set variables.

## Behaviour

1. The agent matches `filePatterns` under `rootDirectory`.
2. The agent connects:
   - `ftps://`: TLS is required. A server without FTPS fails the task.
   - `ftp://`: the agent upgrades to TLS when the server offers it, and uses plain FTP
     otherwise.
   - `implicitFTPS: true`: TLS from the start.
   - `trustSSL: true` skips certificate validation.
3. After login the agent sends `OPTS UTF8 ON` when `enableUtf8: true`, then each line of
   `customCmds`.
4. `clean: true` deletes the remote folder. Otherwise `cleanContents: true` empties it.
5. The agent creates the remote folders it needs and uploads each matched file. With
   `preservePaths: false`, two files with the same name overwrite each other: TBD whether that
   fails the task.
6. The task fails on a login error or on a file that cannot be uploaded.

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
