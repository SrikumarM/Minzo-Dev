# InstallDotNetLegacy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use [`InstallDotNet@1`](InstallDotNet.md) instead. It accepts every
> input below and adds `global.json` support, a download timeout and a check for an existing
> install.

## Purpose

The older .NET installer. It picks the newest SDK or runtime release that fits a version
pattern, installs it, and puts it on `PATH` for the rest of the job.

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
| `packageType` | — | pickList | `sdk` | `runtime`, `sdk` | Yes | Install the full SDK, which contains a runtime, or a runtime on its own. |
| `version` | — | string | `2.2.x` | `<major>.x`, `<major>.<minor>.x`, or one exact version | Yes | Release to install. A pattern with `x` selects the newest release that fits it. |
| `includePreviewVersions` | — | boolean | `false` | `true`, `false` | No | Let a pattern select preview releases as well. Has no effect when `version` is exact. |
| `installationPath` | — | string | `$(Agent.ToolsDirectory)/dotnet` | — | No | Folder to install into. Behaviour step 3 explains how the folder affects reuse. |
| `performMultiLevelLookup` | — | boolean | `false` | `true`, `false` | No | Windows only. Allow the .NET host to look for shared frameworks in the machine-wide install folders too, not only in `installationPath`. |

## Outputs

None.

## Behaviour

1. Resolve `version` against the .NET release index and pick the newest release that fits.
   Preview releases count only when `includePreviewVersions: true`.
2. Download the package for the agent's OS and architecture. The agent takes it from the
   server's externals mirror when the mirror holds it, and from the upstream release URL
   otherwise. How the release index is read when the agent has no internet access: TBD.
3. Extract the package into `installationPath`. Versions installed into the same folder sit
   side by side.
   - Under `$(Agent.ToolsDirectory)` the install survives the job, so later runs on the same
     agent reuse it.
   - Under `$(Agent.TempDirectory)` it is removed when the job ends.
4. Prepend `installationPath` to `PATH` for the later steps of the job.
5. Set `DOTNET_MULTILEVEL_LOOKUP` to match `performMultiLevelLookup`. Other agents ignore it.
6. The task fails when no release fits `version`, or when the download or extraction fails.

## Examples

Install the newest 8.0 SDK:

```yaml
steps:
  - task: InstallDotNetLegacy@1
    inputs:
      packageType: sdk
      version: 8.0.x
```

The same step on the replacement task:

```yaml
steps:
  - task: InstallDotNet@1
    inputs:
      packageType: sdk
      version: 8.0.x
```

## Migrating

See [task-map](../migration/task-map.md).
