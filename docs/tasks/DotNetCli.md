# DotNetCli@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Runs a `dotnet` CLI command on one or more projects or solutions: build, test, pack, publish,
restore, run, push, or any other subcommand. It can also version the packages it packs and
push them to a NuGet feed.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A .NET SDK on the agent's `PATH`. Run `InstallDotNet@1` first when the agent has none. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | connection:cloud | — | — | No | Cloud connection that uses workload identity federation. Integration tests can get cloud credentials from it without a stored secret. |
| `command` | — | pickList | `build` | `build`, `push`, `pack`, `publish`, `restore`, `run`, `test`, `custom` | Yes | The `dotnet` subcommand to run. `push` runs `dotnet nuget push`. Use `custom` for any other subcommand. |
| `publishWebProjects` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `publish`. | Ignore `projects` and publish every web project in the repository. A web project has a `web.config` file or a `wwwroot` folder, or uses a web SDK. |
| `projects` | — | multiLine | — | — | No. Shown when `command` = `build`, `restore`, `run`, `test` or `custom`, or `publishWebProjects` = `false`. | Projects or solutions to act on, as paths or glob patterns relative to the repository root. |
| `custom` | — | string | — | — | When `command` = `custom` | Subcommand to pass to `dotnet`, for example `format`. |
| `arguments` | — | string | — | — | No. Shown when `command` = `build`, `publish`, `run`, `test` or `custom`. | Extra arguments for the subcommand, such as `--configuration Release`. |
| `restoreArguments` | — | string | — | — | No. Shown when `command` = `restore`. | Extra arguments for `dotnet restore`. |
| `publishTestResults` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `test`. | Write TRX results to `$(Agent.TempDirectory)` and publish them, with any coverage, to the run. |
| `testRunTitle` | — | string | — | — | No. Shown when `command` = `test`. | Name of the published test run. |
| `zipAfterPublish` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `publish`. | Zip each publish output folder, then delete the folder. |
| `modifyOutputPath` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `publish`. | When `arguments` sets an output path, put each project's output in a subfolder named after the project. |
| `packagesToPush` | `searchPatternPush` | filePath | `$(Build.ArtifactStagingDirectory)/*.nupkg` | — | When `command` = `push` | Packages to push. Glob patterns separated by `;`. A leading `!` excludes. |
| `nuGetFeedType` | — | pickList | `internal` | `internal`, `external` | When `command` = `push` | Push to a feed of the platform (`internal`) or to an external NuGet server (`external`). |
| `publishPlatformFeed` | `feedPublish` | string | — | — | When `command` = `push` and `nuGetFeedType` = `internal` | Platform feed to push to. |
| `publishFeedCredentials` | `externalEndpoint` | connection:package-feed | — | — | When `command` = `push` and `nuGetFeedType` = `external` | Package-feed connection with the external server's URL and API key. |
| `packagesToPack` | `searchPatternPack` | filePath | `**/*.csproj` | — | When `command` = `pack` | `.csproj` or `.nuspec` files to pack. Glob patterns separated by `;`. A leading `!` excludes. |
| `configuration` | `configurationToPack` | string | `$(BuildConfiguration)` | — | No. Shown when `command` = `pack`. | Build configuration to pack, for project files. |
| `packDirectory` | `outputDir` | filePath | `$(Build.ArtifactStagingDirectory)` | — | No. Shown when `command` = `pack`. | Folder for the new packages. When it is empty, each package goes next to its project. |
| `nobuild` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Skip the build before packing (`--no-build`). |
| `includesymbols` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Also create symbol packages (`--include-symbols`). |
| `includesource` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Put the source files in the package (`--include-source`). |
| `requestTimeout` | — | int | `300000` | — | No | Timeout for each package download request, in milliseconds. The maximum is `600000`. |
| `feedsToUse` | `selectOrConfig` | pickList | `select` | `select`, `config` | When `command` = `restore` | Pick the feeds here (`select`), or use a `NuGet.config` from the repository (`config`). |
| `platformFeed` | `feedRestore` | string | — | — | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Platform feed to restore from, written as `feed` or `project/feed`. It is added to the generated `NuGet.config`. |
| `includeNuGetOrg` | — | boolean | `true` | `true`, `false` | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Add nuget.org to the generated `NuGet.config`. |
| `nugetConfigPath` | — | filePath | — | — | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | Path of the repository's `NuGet.config`. |
| `externalFeedCredentials` | `externalEndpoints` | connection:package-feed | — | — | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | Package-feed connections for the external feeds that `NuGet.config` lists. Leave it empty for platform feeds. |
| `noCache` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `restore`. | Do not use packages from the machine's local cache. |
| `restoreDirectory` | `packagesDirectory` | string | — | — | No. Shown when `command` = `restore`. | Folder to restore packages into. When it is empty, the default NuGet package cache is used. |
| `verbosityRestore` | — | pickList | `Normal` | `-`, `Quiet`, `Minimal`, `Normal`, `Detailed`, `Diagnostic` | No. Shown when `command` = `restore`. | How much detail `restore` writes to the log. |
| `publishPackageMetadata` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `push` and `nuGetFeedType` = `internal`. | Attach run data, such as the run number and commit, to the pushed package. |
| `versioningScheme` | — | pickList | `off` | `off`, `byPrereleaseNumber`, `byEnvVar`, `byBuildNumber`, `bySemVerBuildNumber` | When `command` = `pack` | How to set the package version. `byPrereleaseNumber` gives `X.Y.Z-ci-<datetime>`. `byEnvVar` reads a variable. `byBuildNumber` and `bySemVerBuildNumber` use the run number. Does not work with included referenced projects. |
| `versionEnvVar` | — | string | — | — | When `versioningScheme` = `byEnvVar` and `command` = `pack` | Name of the variable that holds the version, without `$`, `$env` or `%`. |
| `majorVersion` | `requestedMajorVersion` | string | `1` | — | When `versioningScheme` = `byPrereleaseNumber` and `command` = `pack` | `X` in the version `X.Y.Z`. |
| `minorVersion` | `requestedMinorVersion` | string | `0` | — | When `versioningScheme` = `byPrereleaseNumber` and `command` = `pack` | `Y` in the version `X.Y.Z`. |
| `patchVersion` | `requestedPatchVersion` | string | `0` | — | When `versioningScheme` = `byPrereleaseNumber` and `command` = `pack` | `Z` in the version `X.Y.Z`. |
| `buildProperties` | — | string | — | — | No. Shown when `command` = `pack`. | `token=value` pairs separated by `;`. Each `$token$` in the `.nuspec` file becomes its value. |
| `verbosityPack` | — | pickList | `Normal` | `-`, `Quiet`, `Minimal`, `Normal`, `Detailed`, `Diagnostic` | No. Shown when `command` = `pack`. | How much detail `pack` writes to the log. |
| `workingDirectory` | — | filePath | — | — | No. Shown when `command` is not `restore`, `push` or `pack`. | Folder the command runs in. When it is empty, `$(System.DefaultWorkingDirectory)` is used. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds `dotnet` on the `PATH`. When it is missing, the task fails.
3. The task resolves its targets. For `publish` with `publishWebProjects: true`, it searches
   for web projects. Otherwise it matches `projects`, `packagesToPack` or `packagesToPush`. A
   pattern that matches nothing fails the task.
4. For `restore`, it writes a temporary `NuGet.config` with the chosen feeds and the
   credentials from the connections. It deletes the file when the step ends.
5. It runs `dotnet <command>` once per target, adding `arguments` or `restoreArguments`:
   - `test` with `publishTestResults: true` adds a TRX logger and a results folder under
     `$(Agent.TempDirectory)`, then publishes the results to the run.
   - `publish` zips the output when `zipAfterPublish: true`.
   - `pack` sets the version from `versioningScheme` and adds `--no-build`,
     `--include-symbols` and `--include-source` as chosen.
   - `push` runs `dotnet nuget push` for each package, with the API key from
     `publishFeedCredentials`.
6. `platformFeed` and `publishPlatformFeed` name a feed of the platform's package feed. That
   service is backlog. Until it exists, a step that uses either input fails.
7. Output lines go through the secret masker before they reach the log.
8. Any `dotnet` call that exits with a non-zero code fails the task.

## Examples

Build, test and publish a web app:

```yaml
steps:
  - task: DotNetCli@1
    displayName: Build
    inputs:
      command: build
      projects: src/**/*.csproj
      arguments: --configuration Release
  - task: DotNetCli@1
    displayName: Test
    inputs:
      command: test
      projects: test/**/*.Tests.csproj
      arguments: --configuration Release --collect "XPlat Code Coverage"
      testRunTitle: Unit tests
  - task: DotNetCli@1
    displayName: Publish
    inputs:
      command: publish
      publishWebProjects: true
      arguments: --configuration Release --output $(Build.ArtifactStagingDirectory)
      zipAfterPublish: true
```

Pack with a version from a variable, then push to an external feed:

```yaml
variables:
  PACKAGE_VERSION: 2.4.$(Build.BuildId)
steps:
  - task: DotNetCli@1
    displayName: Pack
    inputs:
      command: pack
      packagesToPack: src/Acme.Core/Acme.Core.csproj
      versioningScheme: byEnvVar
      versionEnvVar: PACKAGE_VERSION
  - task: DotNetCli@1
    displayName: Push
    inputs:
      command: push
      packagesToPush: $(Build.ArtifactStagingDirectory)/*.nupkg
      nuGetFeedType: external
      publishFeedCredentials: nuget-public
```

## Migrating

See [task-map](../migration/task-map.md).
