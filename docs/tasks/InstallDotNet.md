# InstallDotNet@1

> Status: implemented after v1, in the second Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Installs a .NET SDK or runtime and puts it on `PATH` for the rest of the job. It can take the
version from a pattern or install every SDK that the repository's `global.json` files ask for.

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
| `packageType` | — | pickList | `sdk` | `runtime`, `sdk` | No | Install the full SDK, which contains a runtime, or a runtime on its own. |
| `useGlobalJson` | — | boolean | `false` | `true`, `false` | No. Shown when `packageType` = `sdk`. | Install the SDK that each `global.json` file names, honouring its `sdk.rollForward` policy. |
| `workingDirectory` | — | filePath | — | — | No. Shown when `useGlobalJson` = `true`. | Folder to search for `global.json` files. Empty means `$(System.DefaultWorkingDirectory)`. |
| `version` | — | string | — | `<major>.x`, `<major>.<minor>.x`, or one exact version | No. Shown when `useGlobalJson` = `false` or `packageType` = `runtime`. | Release to install. A pattern with `x` selects the newest release that fits it. |
| `includePreviewVersions` | — | boolean | `false` | `true`, `false` | No. Shown when `useGlobalJson` = `false` or `packageType` = `runtime`. | Let a pattern select preview releases as well. Has no effect when `version` is exact. |
| `requestTimeout` | — | int | `300000` | A whole number, at most `600000` | No | Time limit for each download request, in milliseconds. |
| `vsVersion` | — | string | — | A full IDE version, major.minor.patch, such as `17.8.3` | No | Install the newest SDK whose release notes list it as compatible with this IDE version. |
| `checkForExistingVersion` | — | boolean | `false` | `true`, `false` | No | Skip the download when the requested version is already installed. Applies only when `installationPath` keeps its default. |
| `installationPath` | — | string | `$(Agent.ToolsDirectory)/dotnet` | — | No | Folder to install into. Behaviour step 4 explains how the folder affects reuse. |
| `performMultiLevelLookup` | — | boolean | `false` | `true`, `false` | No | Windows only. Allow the .NET host to look for shared frameworks in the machine-wide install folders too, not only in `installationPath`. |

## Outputs

None.

## Behaviour

1. Decide which releases to install:
   - `useGlobalJson: true`: find every `global.json` under `workingDirectory`, skipping `.git`
     and `node_modules`. For each one, pick the newest SDK that its `sdk.version` and
     `sdk.rollForward` allow. The policy defaults to `latestPatch`: the same feature band
     (`8.0.3xx`). `feature` and `latestFeature` allow the same major.minor, `minor` and
     `latestMinor` the same major, `major` and `latestMajor` any newer SDK, and `disable` only
     the version itself. Previews count when `sdk.allowPrerelease` is true or `sdk.version` is
     a preview. A `global.json` without `sdk.version` is skipped with a warning.
   - `vsVersion` set: pick the newest SDK whose `vs-version` in the release index is that IDE
     version.
   - Otherwise resolve `version` against the .NET release index. Preview releases count only
     when `includePreviewVersions: true`, or when `version` itself names a preview.
2. With `checkForExistingVersion: true` and the default `installationPath`, skip a release
   whose `<packageType>-<version>.complete` marker is in `installationPath`. The task writes
   that marker after each install.
3. Download each package for the agent's OS and architecture (`tar.gz` on Linux, `zip` on
   Windows) from the upstream release URL, and check it against the sha512 the release index
   publishes. Each request stops after `requestTimeout` milliseconds. The release index is
   read from the internet: an agent without internet access cannot use this task until the
   server's externals mirror exists ([TD-101](../tech-debt.md#register)).
4. Extract into `installationPath`. Versions installed into the same folder sit side by side.
   - Under `$(Agent.ToolsDirectory)` the install survives the job, so later runs on the same
     agent reuse it.
   - Under `$(Agent.TempDirectory)` it is removed when the job ends.
   - Any other folder is the pipeline author's to manage.
5. Prepend `installationPath` to `PATH` and set `DOTNET_ROOT` for the later steps of the job.
6. Set `DOTNET_MULTILEVEL_LOOKUP` to match `performMultiLevelLookup`. Other agents ignore it.
7. The task fails when no release fits, when a `global.json` cannot be parsed, or when a
   download or extraction fails.

## Examples

Install the newest 8.0 SDK:

```yaml
steps:
  - task: InstallDotNet@1
    inputs:
      packageType: sdk
      version: 8.0.x
  - script: dotnet --info
```

Install what the repository's `global.json` asks for, plus an extra runtime for tests:

```yaml
steps:
  - task: InstallDotNet@1
    displayName: SDK from global.json
    inputs:
      useGlobalJson: true
      workingDirectory: $(Build.SourcesDirectory)
  - task: InstallDotNet@1
    displayName: 6.0 runtime for legacy tests
    inputs:
      packageType: runtime
      version: 6.0.x
```

## Migrating

See [task-map](../migration/task-map.md).
