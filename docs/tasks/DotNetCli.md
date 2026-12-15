# DotNetCli@1

> Status: implemented after v1, in the fourth Tier 2 batch (ADR 0028).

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
| `cloudConnection` | `ConnectedServiceName` | connection:cloud | — | — | No | Not supported yet: setting it fails the compile. Cloud connections with workload identity federation are backlog. |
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
| `publishPlatformFeed` | `feedPublish` | connection:package-feed | — | — | When `command` = `push` and `nuGetFeedType` = `internal` | Platform feed to push to: a `package-feed` connection, whose token is the API key. |
| `publishFeedCredentials` | `externalEndpoint` | connection:package-feed | — | — | When `command` = `push` and `nuGetFeedType` = `external` | Package-feed connection with the external server's URL and API key. |
| `packagesToPack` | `searchPatternPack` | filePath | `**/*.csproj` | — | When `command` = `pack` | Project files to pack. Glob patterns separated by `;`. A leading `!` excludes. A `.nuspec` file fails the task: pack it with `NuGetCli@1`. |
| `configuration` | `configurationToPack` | string | `$(BuildConfiguration)` | — | No. Shown when `command` = `pack`. | Build configuration to pack, for project files. |
| `packDirectory` | `outputDir` | filePath | `$(Build.ArtifactStagingDirectory)` | — | No. Shown when `command` = `pack`. | Folder for the new packages. When it is empty, each package goes next to its project. |
| `nobuild` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Skip the build before packing (`--no-build`). |
| `includesymbols` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Also create symbol packages (`--include-symbols`). |
| `includesource` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Put the source files in the package (`--include-source`). |
| `requestTimeout` | — | int | `300000` | — | No | Timeout of each `push`, in milliseconds, passed to `dotnet nuget push --timeout` in whole seconds. The maximum is `600000`. Other commands ignore it. |
| `feedsToUse` | `selectOrConfig` | pickList | `select` | `select`, `config` | When `command` = `restore` | Pick the feeds here (`select`), or use a `NuGet.config` from the repository (`config`). |
| `platformFeed` | `feedRestore` | connection:package-feed | — | — | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Platform feed to restore from: a `package-feed` connection. Its URL is added to the generated `NuGet.config`. |
| `includeNuGetOrg` | — | boolean | `true` | `true`, `false` | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Add nuget.org to the generated `NuGet.config`. |
| `nugetConfigPath` | — | filePath | — | — | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | Path of the repository's `NuGet.config`. |
| `externalFeedCredentials` | `externalEndpoints` | connection:package-feed | — | Comma-separated `package-feed` connection names | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | Package-feed connections for the feeds that `NuGet.config` lists. Each gives its credentials to the sources with its URL. |
| `noCache` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `restore`. | Do not use packages from the machine's local cache. |
| `restoreDirectory` | `packagesDirectory` | string | — | — | No. Shown when `command` = `restore`. | Folder to restore packages into. When it is empty, the default NuGet package cache is used. |
| `verbosityRestore` | — | pickList | `Normal` | `-`, `Quiet`, `Minimal`, `Normal`, `Detailed`, `Diagnostic` | No. Shown when `command` = `restore`. | How much detail `restore` writes to the log. |
| `publishPackageMetadata` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `push` and `nuGetFeedType` = `internal`. | Accepted so that migrated pipelines compile, and has no effect: the platform keeps no package metadata, since it hosts no feed. |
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

1. The agent expands `$(var)` macros in the inputs. A default such as `$(BuildConfiguration)`
   that no variable sets is left out.
2. The task finds `dotnet` on the step's `PATH`, which includes what `InstallDotNet@1` put
   there. When it is missing, the task fails.
3. The task resolves its targets under `System.DefaultWorkingDirectory`. For `publish` with
   `publishWebProjects: true`, it takes every `.csproj`, `.vbproj` and `.fsproj` with a
   `web.config` file or a `wwwroot` folder beside it, or a web SDK. Otherwise it matches
   `projects` (one pattern per line), `packagesToPack` or `packagesToPush`. A pattern that
   matches nothing fails the task. Without `projects`, `build`, `restore`, `run`, `test` and
   `custom` run once, in the working folder.
4. It runs `dotnet <command>` once per target, adding `arguments` or `restoreArguments`. Every
   target runs, also after one fails; a failure of any fails the task.
   - `build`, `run`, `test`, `publish` and `custom` run in `workingDirectory`.
   - `test` with `publishTestResults: true` adds `--logger trx --results-directory <dir>`,
     `<dir>` being a new folder in `$(Agent.TempDirectory)`, then publishes the TRX files
     there as the test run `testRunTitle`, also when tests failed. Do not pass
     `--results-directory` in `arguments` then.
   - `publish` with `modifyOutputPath: true` and an `-o`, `--output` or `--output=` folder in
     `arguments` moves each project's output into a subfolder named after the project. With
     `zipAfterPublish: true`, each output folder becomes `<folder>.zip` and the folder is
     deleted. Without an output folder in `arguments`, there is nothing to zip, and the task
     warns.
   - `pack` adds `--output packDirectory`, `--configuration`, `--no-build`,
     `--include-symbols`, `--include-source`, `-p:<token>=<value>` for each `buildProperties`
     pair, and `--verbosity` (`-` leaves it out). The version goes in as
     `-p:PackageVersion=<version>`: `byPrereleaseNumber` gives
     `X.Y.Z-ci-<yyyyMMdd-HHmmss>` in UTC; `byEnvVar` reads the environment variable or
     pipeline variable `versionEnvVar`; `byBuildNumber` takes the first `X.Y.Z` or `X.Y.Z.W`
     in `$(Build.BuildNumber)`; `bySemVerBuildNumber` takes the whole run number, which must
     be a semantic version. A run number or variable that gives no version fails the task.
5. `restore` handles feeds as `NuGetCli@1` does
   ([NuGetCli.md](NuGetCli.md#behaviour)): `feedsToUse: select` writes a `NuGet.Config` with
   `<clear />`, the `platformFeed` connection and nuget.org, passed with `--configfile`;
   `config` passes `nugetConfigPath` and gives each `externalFeedCredentials` connection to
   the sources with its URL. Credentials go to `dotnet` in
   `NuGetPackageSourceCredentials_<source>` environment variables, never in a file. The
   generated file is deleted when the step ends. `noCache` adds `--no-cache`,
   `restoreDirectory` adds `--packages`, and `verbosityRestore` adds `--verbosity`.
6. `push` runs `dotnet nuget push <package> --source push --api-key <key>` for each package,
   to the `publishPlatformFeed` (`internal`) or `publishFeedCredentials` (`external`)
   connection; both are `package-feed` connections and work the same way. `dotnet nuget push`
   has no config file option, so it runs in a temporary folder whose `NuGet.Config` names the
   connection's URL as the source `push`. The key is a stand-in and the
   credentials go through the environment; only a push to nuget.org sends the connection's token as
   the key, as for `NuGetCli@1` (TD-226).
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
