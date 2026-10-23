# CurlUpload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

## Purpose

Uploads files with `curl`, over any protocol `curl` supports for uploads, such as FTP, FTPS,
SFTP, SCP, HTTP and HTTPS.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | `curl` on the agent's `PATH`. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `files` | — | string | — | A path or minimatch pattern, for example `**/*.zip` | Yes | Files to upload. |
| `authType` | — | pickList | `ServiceEndpoint` | `ServiceEndpoint`, `UserAndPass` | No | `ServiceEndpoint`: take the URL and credentials from a connection. `UserAndPass`: give them as inputs. |
| `serviceEndpoint` | — | connection:generic | — | A `generic` connection | When `authType` = `ServiceEndpoint` | Connection that holds the server URL, user name and password. |
| `username` | — | string | — | — | No. Shown when `authType` = `UserAndPass` | User name for the server. |
| `password` | — | string | — | — | No. Shown when `authType` = `UserAndPass` | Password for the server. Pass it from a secret variable, never as plain text. |
| `url` | — | string | — | A URL that ends with `/` | When `authType` = `UserAndPass` | Upload location, for example `sftp://files.internal/` or `https://uploads.internal/`. |
| `remotePath` | — | string | `upload/$(Build.BuildId)/` | — | No | Subfolder under the URL that receives the files. |
| `options` | — | string | — | — | No | Extra command-line arguments for `curl`. |
| `redirectStderr` | — | boolean | `true` | `true`, `false` | No | Add `--stderr -`, so `curl`'s progress output goes to stdout and is not read as an error. |

## Outputs

None. The task cannot set variables.

## Behaviour

1. The agent expands the inputs and matches `files`. No match fails the task.
2. The agent takes the URL and credentials from `serviceEndpoint`, or from `url`, `username`
   and `password`.
3. The agent runs one `curl` command that uploads every matched file with `-T` to
   `<url><remotePath>`. It adds `-u <user>:<password>` when a user name is set,
   `--stderr -` when `redirectStderr: true`, and then `options`.
4. The password reaches `curl` only through the process environment or a temporary config
   file, never on the logged command line. Which of the two: TBD.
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
