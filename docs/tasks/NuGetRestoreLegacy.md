# NuGetRestoreLegacy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `NuGetCli@1` with `command: restore` instead.

## Purpose

Restores the packages of a solution, or installs the packages listed in a `packages.config`,
with a chosen version of `nuget.exe`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `solution` | — | filePath | `**/*.sln` | A path or glob | Yes | Solution file or `packages.config` to restore. |
| `nugetConfigPath` | — | filePath | — | — | No | `NuGet.config` to use. Passed as `-ConfigFile`. |
| `restoreMode` | — | pickList | `restore` | `restore`, `install` | Yes | `restore` gets the packages a solution needs. `install` installs the packages in a `packages.config`, for example a stand-alone tool package. |
| `noCache` | — | boolean | `false` | `true`, `false` | No | Ignore the local package caches. Passed as `-NoCache`. |
| `nuGetRestoreArgs` | — | string | — | — | No | Extra arguments for `nuget restore` or `nuget install`. |
| `verbosity` | — | pickList | `-` | `-`, `Quiet`, `Normal`, `Detailed` | No | NuGet log level. `-` leaves the NuGet default. |
| `nuGetVersion` | — | pickList | `3.3.0` | `3.3.0`, `3.5.0.1829`, `4.0.0.2283`, `custom` | Yes | `nuget.exe` version to use. `custom` uses the file in `nuGetPath`. |
| `nuGetPath` | — | filePath | — | — | No | Path to a `nuget.exe`. When set, it overrides `nuGetVersion`. |

## Outputs

None.

## Behaviour

1. Choose `nuget.exe`: `nuGetPath` when set, otherwise the `nuGetVersion` copy. Where the
   agent gets the listed versions: TBD.
2. For each match of `solution`, run `nuget <restoreMode>` with `-ConfigFile` from
   `nugetConfigPath`, `-NoCache` when `noCache: true`, `-Verbosity` unless `verbosity` is
   `-`, and `nuGetRestoreArgs`.
3. Feed credentials: none are added. Run `NuGetFeedAuth@1` first when a private feed needs
   them.
4. A non-zero exit code from `nuget.exe` fails the task.

## Examples

```yaml
steps:
  - task: NuGetRestoreLegacy@1
    inputs:
      solution: src/Legacy.sln
      restoreMode: restore
      nuGetVersion: 4.0.0.2283
```

## Migrating

See [task-map](../migration/task-map.md).
