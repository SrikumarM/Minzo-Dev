# InstallNodeLegacy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use [`InstallNode@1`](InstallNode.md) instead. It works the same way;
> its version input is named `version` where this task has `versionSpec`.

## Purpose

The older Node.js installer. It installs a Node.js version, chosen by a version range or read
from a version file such as `.nvmrc`, and puts it on `PATH` for the rest of the job.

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
| `versionSource` | — | pickList | `spec` | `spec`, `fromFile` | Yes | Take the version from `versionSpec`, or read it from the file at `versionFilePath`. |
| `versionSpec` | — | string | `6.x` | A semver range, such as `20.x` or `>=18.17.0` | No. Shown when `versionSource` = `spec`. | Node.js version or range to install. |
| `versionFilePath` | — | string | — | — | No. Shown when `versionSource` = `fromFile`. | Path of the `.nvmrc` file, or a file in the same format. |
| `checkLatest` | — | boolean | `false` | `true`, `false` | No | Look up the newest release that fits the range on every run, and download it when the cache does not have it. |
| `force32bit` | — | boolean | `false` | `true`, `false` | No | Windows only. Install the 32-bit build on a 64-bit agent. |
| `nodejsMirror` | — | string | `https://nodejs.org/dist` | A base URL laid out like the official distribution site | No | Where to download Node.js builds and the release index from. |
| `retryCountOnDownloadFails` | — | string | `5` | A whole number, `0` or more | No | Extra attempts when a download fails. |
| `delayBetweenRetries` | — | string | `1000` | A whole number, `0` or more | No | Wait between download attempts, in milliseconds. |

## Outputs

None.

## Behaviour

Same as [`InstallNode@1`](InstallNode.md#behaviour), with `versionSpec` in place of `version`:

1. Get the range from `versionSpec` or `versionFilePath`.
2. Reuse a cached version under `$(Agent.ToolsDirectory)` that fits, unless
   `checkLatest: true`.
3. Otherwise download the newest fitting release, from the server's externals mirror when it
   holds the file and from `nodejsMirror` otherwise, with the configured retries.
4. Extract into the tool cache and prepend it to `PATH` for the later steps of the job.
5. The task fails when no release fits or the download still fails after its retries.

## Examples

```yaml
steps:
  - task: InstallNodeLegacy@1
    inputs:
      versionSpec: 20.x
```

The same step on the replacement task:

```yaml
steps:
  - task: InstallNode@1
    inputs:
      version: 20.x
```

## Migrating

See [task-map](../migration/task-map.md).
