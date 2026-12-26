# InstallGo@1

> Status: implemented after v1, in the second Tier 2 batch (ADR 0028).

> Tier: T2. Implemented after the v1 core.

## Purpose

Installs a Go toolchain version, adds it to `PATH`, and can set `GOPATH` and `GOBIN` for the
rest of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `version` | — | string | `1.10` | A Go release number, such as `1.23.4` | Yes | Toolchain release to use. |
| `goPath` | — | string | — | — | No | Value for the `GOPATH` environment variable in later steps. Empty leaves `GOPATH` alone. |
| `goBin` | — | string | — | — | No | Value for the `GOBIN` environment variable in later steps. Empty leaves `GOBIN` alone. |
| `goDownloadUrl` | — | string | `https://dl.google.com/go` | A base URL laid out like the official download site | No | Where to download Go archives from. Point it at an internal mirror or a compatible Go distribution. It must be `https`; plain `http` works only to `localhost`, and a redirect to plain `http` fails the step. |

## Outputs

None.

## Behaviour

1. Look for `version` in the tool cache, `$(Agent.ToolsDirectory)/go/<version>/<arch>`. A
   complete cached copy is used as it is. `version` is an exact release: `1.23` does not pick
   the newest `1.23.x`.
2. Otherwise download `<goDownloadUrl>/go<version>.<os>-<arch>.<ext>` for the agent's OS and
   architecture: `tar.gz` on Linux, `zip` on Windows. Retries, proxy and certificates follow the
   agent's download rules ([agents.md](../agents.md#tool-cache)); a 404 is not tried again.
   The server's externals mirror is not used yet (TD-101).
3. Check the archive against the sha256 at `<archive URL>.sha256`. A mismatch fails the task,
   and so does an answer there that is not a sha256, such as the web page `https://go.dev/dl`
   serves for that path: use the file host behind it, the default. A mirror that publishes no
   checksum (404, or 403 as S3-style hosts answer for a missing file) gives a warning.
4. Extract the archive into the tool cache and mark the folder complete.
5. Prepend the toolchain's `bin` folder to `PATH`, and set `GOROOT`, for the later steps of the
   job.
6. Set `GOPATH` and `GOBIN` when those inputs have values.
7. The task fails when the release does not exist for the agent's platform, or when the
   download fails.

## Examples

```yaml
steps:
  - task: InstallGo@1
    inputs:
      version: '1.23.4'
      goPath: $(Agent.TempDirectory)/gopath
  - script: go build ./...
```

Download from an internal mirror:

```yaml
steps:
  - task: InstallGo@1
    inputs:
      version: '1.22.9'
      goDownloadUrl: https://mirror.example.internal/golang
```

## Migrating

See [task-map](../migration/task-map.md).
