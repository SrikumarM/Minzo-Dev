# NuGetCli@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Runs `nuget.exe` to restore packages, pack projects or `.nuspec` files, push packages, or run any
other NuGet command. It targets .NET Framework style projects. For SDK-style projects, use
`DotNetCli@1`, with `NuGetFeedAuth@1` for private feeds.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows. Linux and macOS need Mono to run `nuget.exe`; support there: TBD. |
| Automatic demands | None. Which `nuget.exe` the task runs (bundled, `InstallNuGet@1`, or on `PATH`): TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

A *platform feed* below is a feed reached through a `package-feed` connection of the same name.

### Command

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `command` | — | pickList | `restore` | `restore`, `pack`, `push`, `custom` | Yes | NuGet command to run. `custom` runs any command with your own arguments. |
| `arguments` | — | string | — | — | Yes, when `command` = `custom` | Command and arguments passed to `nuget.exe`. |

### Restore

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `restoreSolution` | `solution` | filePath | `**/*.sln` | A path or glob | Yes, when `command` = `restore` | Solution, `packages.config` or `project.json` whose packages to restore. |
| `feedsToUse` | `selectOrConfig` | pickList | `select` | `select` (feeds chosen here), `config` (feeds in my `NuGet.config`) | Yes, when `command` = `restore` | Where the restore feeds come from. |
| `platformFeed` | `feedRestore` | string | — | A feed name, optionally `group/feed` | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Platform feed to put in the generated `NuGet.config`. |
| `includeNuGetOrg` | — | boolean | `true` | `true`, `false` | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Also put the public nuget.org feed in the generated `NuGet.config`. |
| `nugetConfigPath` | — | filePath | — | — | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | The repository's `NuGet.config` that lists the restore feeds. |
| `externalFeedCredentials` | `externalEndpoints` | connection:package-feed | — | Comma-separated `package-feed` connection names | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | Connections for the feeds named in `nugetConfigPath`. Each brings its own URL and token. |
| `noCache` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `restore`. | Do not use packages from the local machine caches. |
| `disableParallelProcessing` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `restore`. | Restore packages one at a time instead of in parallel. |
| `restoreDirectory` | `packagesDirectory` | filePath | — | — | No. Shown when `command` = `restore`. | Folder to restore packages into. Empty means a `packages/` folder next to the solution or `packages.config`. |
| `verbosityRestore` | — | pickList | `Detailed` | `Quiet`, `Normal`, `Detailed` | No. Shown when `command` = `restore`. | How much NuGet writes to the log. |

### Push

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packagesToPush` | `searchPatternPush` | string | `$(Build.ArtifactStagingDirectory)/**/*.nupkg;!$(Build.ArtifactStagingDirectory)/**/*.symbols.nupkg` | Paths or globs, separated by `;` | Yes, when `command` = `push` | `.nupkg` files to push. |
| `nuGetFeedType` | — | pickList | `internal` | `internal` (a platform feed), `external` (any other NuGet server) | Yes, when `command` = `push` | Kind of target feed. |
| `publishPlatformFeed` | `feedPublish` | string | — | A feed name, optionally `group/feed` | Yes, when `command` = `push` and `nuGetFeedType` = `internal` | Platform feed to push to. |
| `publishPackageMetadata` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `push` and `nuGetFeedType` = `internal`. | Attach run data (run number, repository, commit) to the pushed packages. Where the platform keeps that data: TBD. |
| `allowPackageConflicts` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `push` and `nuGetFeedType` = `internal`. | Treat a `409 Conflict` for a version that already exists as a skip, not a failure. Behind a web proxy: TBD. |
| `requestTimeout` | — | string | — | Whole seconds, `0` to `600` | No. Shown when `command` = `push`. | Push timeout in seconds. Empty means the NuGet default of 300 seconds. Values above 600 are capped at 600. |
| `publishFeedCredentials` | `externalEndpoint` | connection:package-feed | — | One `package-feed` connection | Yes, when `command` = `push` and `nuGetFeedType` = `external` | Connection to the NuGet server to push to. Its token is used as the API key. |
| `verbosityPush` | — | pickList | `Detailed` | `Quiet`, `Normal`, `Detailed` | No. Shown when `command` = `push`. | How much NuGet writes to the log. |

### Pack

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packagesToPack` | `searchPatternPack` | string | `**/*.csproj` | Paths or globs, separated by `;`. A leading `!` excludes. | Yes, when `command` = `pack` | `.csproj` or `.nuspec` files to pack, for example `**/*.csproj;!**/*.Tests.csproj`. |
| `configuration` | `configurationToPack` | string | `$(BuildConfiguration)` | — | No. Shown when `command` = `pack`. | Build configuration to pack when the input is a `.csproj`. |
| `packDestination` | `outputDir` | filePath | `$(Build.ArtifactStagingDirectory)` | — | No. Shown when `command` = `pack`. | Folder for the new packages. Empty means the source root. |
| `versioningScheme` | — | pickList | `off` | `off`, `byPrereleaseNumber` (date and time), `byEnvVar` (an environment variable), `byBuildNumber` (the run number) | Yes, when `command` = `pack` | How the task sets the package version. Cannot be combined with `includeReferencedProjects`. |
| `includeReferencedProjects` | — | boolean | `false` | `true`, `false` | No. Shown when `versioningScheme` = `off` and `command` = `pack`. | Pack referenced projects too. A referenced project with a `.nuspec` of the same name becomes a dependency; any other is packed into the package. |
| `versionEnvVar` | — | string | — | A variable name without `$`, `$env:` or `%` | Yes, when `versioningScheme` = `byEnvVar` and `command` = `pack` | Environment variable that holds the version. |
| `majorVersion` | `requestedMajorVersion` | string | `1` | — | Yes, when `versioningScheme` = `byPrereleaseNumber` and `command` = `pack` | `X` in the generated `X.Y.Z-ci-<datetime>` version. |
| `minorVersion` | `requestedMinorVersion` | string | `0` | — | Yes, when `versioningScheme` = `byPrereleaseNumber` and `command` = `pack` | `Y` in the generated version. |
| `patchVersion` | `requestedPatchVersion` | string | `0` | — | Yes, when `versioningScheme` = `byPrereleaseNumber` and `command` = `pack` | `Z` in the generated version. |
| `packTimezone` | — | pickList | `utc` | `utc`, `local` (agent local time) | No. Shown when `versioningScheme` = `byPrereleaseNumber` and `command` = `pack`. | Time zone for the date and time part of the version. `utc` keeps versions in order across agents. |
| `includeSymbols` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Also create a symbols package with sources and symbols. |
| `toolPackage` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `pack`. | Put the project output in the package's `tools` folder. |
| `buildProperties` | — | string | — | `token=value` pairs, separated by `;` | No. Shown when `command` = `pack`. | Values for `$token$` placeholders in the `.nuspec`. Quoted strings are allowed. |
| `basePath` | — | filePath | — | — | No. Shown when `command` = `pack`. | Base folder for the files that the `.nuspec` lists. |
| `verbosityPack` | — | pickList | `Detailed` | `Quiet`, `Normal`, `Detailed` | No. Shown when `command` = `pack`. | How much NuGet writes to the log. |

## Outputs

None.

## Behaviour

1. Credentials:
   - For each platform feed the command uses, and each connection in
     `externalFeedCredentials` or `publishFeedCredentials`, take the URL and token from the
     `package-feed` connection.
   - Write them to a temporary `NuGet.config` that the task passes with `-ConfigFile`. The
     repository's own files are not changed.
   - The secret masker hides the tokens in the log.
2. `restore`:
   - `feedsToUse: select`: generate a `NuGet.config` with `platformFeed`, plus nuget.org when
     `includeNuGetOrg: true`.
   - `feedsToUse: config`: use `nugetConfigPath`, with credentials from
     `externalFeedCredentials`.
   - Run `nuget restore` for each match of `restoreSolution`, applying `noCache`,
     `disableParallelProcessing`, `restoreDirectory` and `verbosityRestore`.
3. `pack`:
   - Run `nuget pack` for each match of `packagesToPack`, into `packDestination`.
   - Set the version from `versioningScheme`: `byPrereleaseNumber` builds
     `majorVersion.minorVersion.patchVersion-ci-<datetime>` in `packTimezone`; `byEnvVar`
     reads `versionEnvVar`; `byBuildNumber` takes the version from `$(Build.BuildNumber)`.
     A run number that holds no version fails the task.
4. `push`:
   - Run `nuget push` for each match of `packagesToPush`, to `publishPlatformFeed` or to
     `publishFeedCredentials`.
   - With `allowPackageConflicts: true`, a `409 Conflict` reply counts as skipped.
   - `requestTimeout` sets the push timeout.
5. `custom`: run `nuget <arguments>` with the temporary `NuGet.config` from step 1.
6. A non-zero exit code from `nuget.exe` fails the task.

## Examples

Restore from a platform feed and nuget.org:

```yaml
steps:
  - task: NuGetCli@1
    inputs:
      command: restore
      restoreSolution: src/Legacy.sln
      feedsToUse: select
      platformFeed: nuget-internal
      includeNuGetOrg: true
```

Pack with a date-based version, then push to another server:

```yaml
steps:
  - task: NuGetCli@1
    inputs:
      command: pack
      packagesToPack: src/**/*.csproj;!src/**/*.Tests.csproj
      versioningScheme: byPrereleaseNumber
      majorVersion: '2'
      minorVersion: '1'
      patchVersion: '0'
  - task: NuGetCli@1
    inputs:
      command: push
      nuGetFeedType: external
      publishFeedCredentials: nuget-partner
```

## Migrating

See [task-map](../migration/task-map.md).
