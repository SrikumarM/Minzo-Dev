# InstallGo@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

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
| `goDownloadUrl` | — | string | `https://go.dev/dl` | A base URL laid out like the official download site | No | Where to download Go archives from. Point it at an internal mirror or a compatible Go distribution. |

## Outputs

None.

## Behaviour

1. Look for `version` in the tool cache under `$(Agent.ToolsDirectory)`. A complete cached
   copy is used as it is.
2. Otherwise download the archive for the agent's OS and architecture. The agent asks the
   server's externals mirror first. When the mirror does not hold the file, it downloads
   `<goDownloadUrl>/go<version>.<os>-<arch>.<ext>`.
3. Extract the archive into the tool cache and mark the folder complete.
4. Prepend the toolchain's `bin` folder to `PATH`, and set `GOROOT`, for the later steps of the
   job.
5. Set `GOPATH` and `GOBIN` when those inputs have values.
6. The task fails when the release does not exist for the agent's platform, or when the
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
