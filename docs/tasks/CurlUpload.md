# CurlUpload@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Uploads files with `curl`, over any protocol `curl` supports for uploads, such as FTP, FTPS,
SFTP, SCP, HTTP and HTTPS.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | `curl` on the step's `PATH`. Without it, the task fails. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `files` | — | string | — | A path or minimatch pattern, for example `**/*.zip` | Yes | Files to upload. |
| `authType` | — | pickList | `ServiceEndpoint` | `ServiceEndpoint`, `UserAndPass` | No | `ServiceEndpoint`: take the URL and credentials from a connection. `UserAndPass`: give them as inputs. |
| `serviceEndpoint` | — | connection:generic | — | A `generic` connection | When `authType` = `ServiceEndpoint` | Connection that holds the server URL, and a user name and password or a token. |
| `username` | — | string | — | — | No. Shown when `authType` = `UserAndPass` | User name for the server. |
| `password` | — | string | — | — | No. Shown when `authType` = `UserAndPass` | Password for the server. Pass it from a secret variable, never as plain text. |
| `url` | — | string | — | A URL that ends with `/` | When `authType` = `UserAndPass` | Upload location, for example `sftp://files.internal/` or `https://uploads.internal/`. |
| `remotePath` | — | string | `upload/$(Build.BuildId)/` | — | No | Subfolder under the URL that receives the files. |
| `options` | — | string | — | — | No | Extra command-line arguments for `curl`. |
| `redirectStderr` | — | boolean | `true` | `true`, `false` | No | Add `--stderr -`, so `curl`'s progress output goes to stdout and is not read as an error. |

## Outputs

None. The task cannot set variables.

## Behaviour

1. The agent expands the inputs and matches `files` under `System.DefaultWorkingDirectory`. No
   match fails the task.
2. The agent takes the URL and credentials from `serviceEndpoint`, or from `url`, `username`
   and `password`.
3. The agent runs one `curl` command that uploads every matched file with `-T <file> <url>`, to
   `<url>/<remotePath>`. One `-T` per file, instead of one `-T {a,b}` list, keeps file names
   with commas or braces working. A URL without a trailing `/` gets one. A `remotePath` set to `''`
   uploads to the URL itself; a left-out one takes the default. For `ftp://`, `ftps://` and
   `sftp://` the command adds `--ftp-create-dirs`, so the folders of `remotePath` are created.
   It always adds `--fail-early`, so the first file that cannot be uploaded stops the upload and
   fails the task, instead of `curl` going on and exiting with the last file's code.
   It adds `--stderr -` when `redirectStderr: true`, and then `options`.
4. The credentials reach `curl` only through a temporary config file in
   `Agent.TempDirectory`, readable by the agent's user only, given with `-K` and deleted when
   `curl` ends. A user name and password go in as `curl`'s `user` option. A connection that
   holds a token sends it as an `Authorization: Bearer` header instead. The logged command line
   names only the config file, and the masker hides the password in the log, also when it was
   typed in as plain text.
5. A non-zero `curl` exit code fails the task.

## Examples

Upload release archives over SFTP with a connection:

```yaml
steps:
  - task: CurlUpload@1
    inputs:
      files: $(Build.ArtifactStagingDirectory)/*.zip
      serviceEndpoint: release-sftp
      remotePath: releases/$(Build.BuildNumber)/
```

Upload to an HTTP endpoint with credentials from secret variables:

```yaml
steps:
  - task: CurlUpload@1
    inputs:
      files: out/report.html
      authType: UserAndPass
      url: https://reports.internal/upload/
      username: $(ReportUser)
      password: $(ReportPassword)
      remotePath: ''
      options: --fail --retry 3
```

## Migrating

See [task-map](../migration/task-map.md).
