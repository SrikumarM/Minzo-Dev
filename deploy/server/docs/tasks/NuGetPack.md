# NuGetPack@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `NuGetCli@1` with `command: pack` instead.

## Purpose

Creates NuGet packages from `.csproj` or `.nuspec` files with `nuget pack`, and can stamp an
automatic version on them.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows |
| Automatic demands | `Cmd` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `searchPattern` | — | string | `**\*.csproj` | Paths or globs, separated by `;`. A leading `-:` excludes. | Yes | `.csproj` or `.nuspec` files to pack, for example `**\*.csproj;-:**\*.Tests.csproj`. |
| `outputdir` | — | filePath | — | — | No | Folder for the new packages. Empty means the folder of each `.csproj` or `.nuspec`. |
| `includeReferencedProjects` | — | boolean | `false` | `true`, `false` | No | Pack referenced projects too. A referenced project with a `.nuspec` of the same name becomes a dependency; any other is packed into the package. Cannot be combined with automatic versioning. |
| `versionByBuild` | — | pickList | `false` | `false` (off), `byPrereleaseNumber` (date and time), `byEnvVar` (an environment variable), `true` (the run number) | Yes | How the task sets the package version. Cannot be combined with `includeReferencedProjects`. |
| `versionEnvVar` | — | string | — | A variable name without `$`, `$env:` or `%` | Yes, when `versionByBuild` = `byEnvVar` | Environment variable that holds the version. |
| `requestedMajorVersion` | — | string | `1` | — | Yes, when `versionByBuild` = `byPrereleaseNumber` | `X` in the generated `X.Y.Z-ci-<datetime>` version. |
| `requestedMinorVersion` | — | string | `0` | — | Yes, when `versionByBuild` = `byPrereleaseNumber` | `Y` in the generated version. |
| `requestedPatchVersion` | — | string | `0` | — | Yes, when `versionByBuild` = `byPrereleaseNumber` | `Z` in the generated version. |
| `configurationToPack` | — | string | `$(BuildConfiguration)` | — | No | Build configuration to pack when the input is a `.csproj`. |
| `buildProperties` | — | string | — | Properties separated by `;` | No | Build properties for the pack. |
| `nuGetAdditionalArgs` | — | string | — | — | No | Extra arguments for `nuget pack`. |
| `nuGetPath` | — | filePath | — | — | No | Path to a `nuget.exe`. Empty means the copy the task brings. |

## Outputs

None.

## Behaviour

1. Choose `nuget.exe`: `nuGetPath` when set, otherwise the copy the task brings.
2. Work out the version:
   - `false`: the version in the project or `.nuspec`.
   - `byPrereleaseNumber`: `requestedMajorVersion.requestedMinorVersion.requestedPatchVersion-ci-<datetime>`.
   - `byEnvVar`: the value of `versionEnvVar`.
   - `true`: the version found in `$(Build.BuildNumber)`. A run number with no version in it
     fails the task.
3. For each match of `searchPattern`, run `nuget pack` with `-OutputDirectory`,
   `-IncludeReferencedProjects`, the configuration, `buildProperties`, the version, and
   `nuGetAdditionalArgs`.
4. A non-zero exit code from `nuget.exe` fails the task.

## Examples

```yaml
steps:
  - task: NuGetPack@1
    inputs:
      searchPattern: src\**\*.nuspec
      outputdir: $(Build.ArtifactStagingDirectory)\packages
      versionByBuild: byEnvVar
      versionEnvVar: PACKAGE_VERSION
```

## Migrating

See [task-map](../migration/task-map.md).
