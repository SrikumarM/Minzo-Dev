# InstallNuGet@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Installs a version of the NuGet command-line client and puts it on `PATH`, so `NuGetCli@1` and
script steps in the rest of the job use that version.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows. On Linux the client needs a Mono runtime on the agent. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `versionSpec` | — | string | — | An exact version or a range, with `x` as a wildcard: `6.x`, `5.11.x`, `6.12.1`, `>=6.0.0-0` | No | Client version to install. A range that should match pre-releases must name major, minor, patch and a pre-release part. Empty lets the task choose a version. |
| `checkLatest` | — | boolean | `false` | `true`, `false` | No | Look up the newest release that fits `versionSpec` on every run, and download it when the cache does not have it. This costs a lookup each run, and a new upstream release can change the build without warning. |

## Outputs

None.

## Behaviour

1. Read the published list of client releases, from the server's externals mirror when it
   holds a copy and from upstream when it does not. Pick the newest release that fits
   `versionSpec`. Which version an empty `versionSpec` selects: TBD.
2. Without `checkLatest`, a cached version that fits is used before any lookup.
3. Reuse a complete copy from the tool cache under `$(Agent.ToolsDirectory)` when there is
   one. Otherwise download the client: from the externals mirror when it holds the file, from
   the upstream distribution site when it does not.
4. Store the client in the tool cache, mark the folder complete, and prepend it to `PATH` for
   the later steps of the job.
5. The task fails when no release fits `versionSpec`, or when the download fails.

## Examples

```yaml
steps:
  - task: InstallNuGet@1
    inputs:
      versionSpec: 6.x
  - script: nuget help
```

## Migrating

See [task-map](../migration/task-map.md).
