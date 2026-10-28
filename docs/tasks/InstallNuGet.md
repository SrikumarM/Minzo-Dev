# InstallNuGet@1

> Status: implemented after v1, in the second Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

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

1. Without `checkLatest`, the newest cached version under `$(Agent.ToolsDirectory)/NuGet` that
   fits `versionSpec` is used before any lookup.
2. Otherwise read the published list of client releases from the upstream distribution site
   and pick the newest release that fits `versionSpec`. An empty `versionSpec` selects the
   newest release that is not a preview. The server's externals mirror is not used yet
   ([TD-101](../tech-debt.md#register)).
3. Download `nuget.exe` from the upstream distribution site into the tool cache and mark the
   folder complete. On Linux the task also writes a `nuget` script there that runs
   `mono nuget.exe`.
4. Prepend the folder to `PATH` for the later steps of the job.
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
