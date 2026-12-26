# InstallNode@1

> Status: implemented after v1, in the second Tier 2 batch (ADR 0028).

> Tier: T2. Implemented after the v1 core.

## Purpose

Installs a Node.js version, chosen by a version range or read from a version file such as
`.nvmrc`, and puts it on `PATH` for the rest of the job.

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
| `versionSource` | — | pickList | `spec` | `spec`, `fromFile` | Yes | Take the version from `version`, or read it from the file at `versionFilePath`. |
| `version` | — | string | `10.x` | A semver range, such as `22.x`, `20.11.1` or `>=20.10.0` | No. Shown when `versionSource` = `spec`. | Node.js version or range to install. |
| `versionFilePath` | — | string | — | — | No. Shown when `versionSource` = `fromFile`. | Path of a file that holds the version, such as `src/.nvmrc`. |
| `checkLatest` | — | boolean | `false` | `true`, `false` | No | Look up the newest release that fits the range on every run, and download it when the cache does not have it. Costs a lookup on each run. |
| `force32bit` | — | boolean | `false` | `true`, `false` | No | Windows only. Install the 32-bit build on a 64-bit agent. |
| `nodejsMirror` | — | string | `https://nodejs.org/dist` | A base URL laid out like the official distribution site | No | Where to download Node.js builds and the release index from. It must be `https`; plain `http` works only to `localhost`, and a redirect to plain `http` fails the step. |
| `retryCountOnDownloadFails` | — | string | `5` | A whole number, `0` or more | No | Extra attempts when a download fails. |
| `delayBetweenRetries` | — | string | `1000` | A whole number, `0` or more | No | Wait between download attempts, in milliseconds. |

## Outputs

None.

## Behaviour

1. Get the version range from `version`, or from the first line of `versionFilePath` when
   `versionSource: fromFile`. A range is a version, a partial version (`22`, `22.11`), a
   version with `x`, comparators (`>=`, `>`, `<=`, `<`, `~`, `^`) joined by spaces, or
   alternatives joined by `||`. An alias such as `lts/*` or `node` fails the task.
2. Without `checkLatest`, use the newest cached version under
   `$(Agent.ToolsDirectory)/node` that fits the range, and stop there.
3. Otherwise read `<nodejsMirror>/index.json` and pick the newest release that fits and has a
   build for the agent. The server's externals mirror is not used yet
   (TD-101).
4. Download the archive for the agent's OS and architecture (`tar.gz` on Linux, `zip` on
   Windows), or the 32-bit build when
   `force32bit: true`. A failed download is tried again up to `retryCountOnDownloadFails`
   times, `delayBetweenRetries` milliseconds apart.
5. Check the archive against its line in `<nodejsMirror>/v<version>/SHASUMS256.txt`. A
   mismatch fails the task; a mirror that publishes no checksum gives a warning. Proxy and
   certificates follow the agent's download rules ([agents.md](../agents.md#tool-cache)).
6. Extract into the tool cache, mark the folder complete, and prepend the folder that holds
   `node` to `PATH` for the later steps of the job.
7. The task fails when no release fits the range, when the version file is missing or empty,
   or when the download still fails after its retries.

## Examples

```yaml
steps:
  - task: InstallNode@1
    inputs:
      version: 22.x
  - script: npm ci && npm test
```

Read the version from `.nvmrc` and download through an internal mirror:

```yaml
steps:
  - task: InstallNode@1
    inputs:
      versionSource: fromFile
      versionFilePath: $(Build.SourcesDirectory)/.nvmrc
      nodejsMirror: https://mirror.example.internal/nodejs/dist
      retryCountOnDownloadFails: '3'
```

## Migrating

See [task-map](../migration/task-map.md).
