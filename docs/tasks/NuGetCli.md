# NuGetCli@1

> Status: implemented after v1, in the fourth Tier 2 batch (ADR 0028).

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Runs `nuget.exe` to restore packages, pack projects or `.nuspec` files, push packages, or run any
other NuGet command. It targets .NET Framework style projects. For SDK-style projects, use
`DotNetCli@1`, with `NuGetFeedAuth@1` for private feeds.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows. Linux and macOS when Mono is installed: `InstallNuGet@1` puts a `nuget` wrapper on `PATH` there that runs `nuget.exe` under Mono. |
| Automatic demands | None. The task runs the `nuget` on the step's `PATH`; run `InstallNuGet@1` first when the agent has none. The task ships no `nuget.exe` of its own. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

A *platform feed* below is a `package-feed` connection: the platform hosts no feed of its own.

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
| `platformFeed` | `feedRestore` | connection:package-feed | — | One `package-feed` connection | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Platform feed to put in the generated `NuGet.config`. |
| `includeNuGetOrg` | — | boolean | `true` | `true`, `false` | No. Shown when `feedsToUse` = `select` and `command` = `restore`. | Also put the public nuget.org feed in the generated `NuGet.config`. |
| `nugetConfigPath` | — | filePath | — | — | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | The repository's `NuGet.config` that lists the restore feeds. |
| `externalFeedCredentials` | `externalEndpoints` | connection:package-feed | — | Comma-separated `package-feed` connection names | No. Shown when `feedsToUse` = `config` and `command` = `restore`. | Connections for the feeds named in `nugetConfigPath`. Each brings its own URL and credentials. |
| `noCache` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `restore`. | Do not use packages from the local machine caches. |
| `disableParallelProcessing` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `restore`. | Restore packages one at a time instead of in parallel. |
| `restoreDirectory` | `packagesDirectory` | filePath | — | — | No. Shown when `command` = `restore`. | Folder to restore packages into. Empty means a `packages/` folder next to the solution or `packages.config`. |
| `verbosityRestore` | — | pickList | `Detailed` | `Quiet`, `Normal`, `Detailed` | No. Shown when `command` = `restore`. | How much NuGet writes to the log. |

### Push

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packagesToPush` | `searchPatternPush` | string | `$(Build.ArtifactStagingDirectory)/**/*.nupkg;!$(Build.ArtifactStagingDirectory)/**/*.symbols.nupkg` | Paths or globs, separated by `;` | Yes, when `command` = `push` | `.nupkg` files to push. |
| `nuGetFeedType` | — | pickList | `internal` | `internal` (a platform feed), `external` (any other NuGet server) | Yes, when `command` = `push` | Kind of target feed. |
| `publishPlatformFeed` | `feedPublish` | connection:package-feed | — | One `package-feed` connection | Yes, when `command` = `push` and `nuGetFeedType` = `internal` | Platform feed to push to. Its token is the API key. |
| `publishPackageMetadata` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `push` and `nuGetFeedType` = `internal`. | Accepted so that migrated pipelines compile, and has no effect: the platform keeps no package metadata, since it hosts no feed. |
| `allowPackageConflicts` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `push` and `nuGetFeedType` = `internal`. | Treat a `409 Conflict` for a version that already exists as a skip, not a failure. The task passes `-SkipDuplicate`, so NuGet decides from the reply, behind a web proxy too. |
| `requestTimeout` | — | string | — | Whole seconds, `0` to `600` | No. Shown when `command` = `push`. | Push timeout in seconds. Empty means the NuGet default of 300 seconds. Values above 600 are capped at 600. |
| `publishFeedCredentials` | `externalEndpoint` | connection:package-feed | — | One `package-feed` connection | Yes, when `command` = `push` and `nuGetFeedType` = `external` | Connection to the NuGet server to push to. Its token is used as the API key. |
| `verbosityPush` | — | pickList | `Detailed` | `Quiet`, `Normal`, `Detailed` | No. Shown when `command` = `push`. | How much NuGet writes to the log. |

### Pack

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packagesToPack` | `searchPatternPack` | string | `**/*.csproj` | Paths or globs, separated by `;`. A leading `!` excludes. | Yes, when `command` = `pack` | `.csproj` or `.nuspec` files to pack, for example `**/*.csproj;!**/*.Tests.csproj`. |
| `configuration` | `configurationToPack` | string | `$(BuildConfiguration)` | — | No. Shown when `command` = `pack`. | Build configuration to pack when the input is a `.csproj`. The agent escapes `%`, `;` and `,` in it (as `%25`, `%3B`, `%2C`), so it stays one entry of `-Properties`. |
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

1. Find `nuget` on the step's `PATH`. Without it, the task fails and says to run
   `InstallNuGet@1` first.
2. Credentials never go into a file. NuGet reads a source's credentials from the environment
   variable `NuGetPackageSourceCredentials_<source name>`, as `Username=<user>;Password=<password>`
   (a token goes as the password of the user name `token`). The task sets these variables for
   the `nuget` process only. A `NuGet.Config` the task writes lists sources and nothing else,
   lives in `Agent.TempDirectory`, and is deleted when the step ends. The repository's files
   are not changed. The secret masker hides the tokens in the log.
3. `restore`:
   - `feedsToUse: select`: write a `NuGet.Config` with `<clear />`, the `platformFeed`
     connection's URL as the source `feed`, and nuget.org when `includeNuGetOrg: true`. Pass it
     with `-ConfigFile`.
   - `feedsToUse: config`: pass `nugetConfigPath` with `-ConfigFile`. Each connection in
     `externalFeedCredentials` gives its credentials to every source of that file whose URL is
     the connection's URL, ignoring case and a trailing `/`. With `nugetConfigPath` empty,
     NuGet searches for its config as usual, and the sources come from every `NuGet.Config`
     under `Build.SourcesDirectory`. A connection that matches no source is a warning.
   - Run `nuget restore <file> -NonInteractive` for each match of `restoreSolution`, with
     `-NoCache`, `-DisableParallelProcessing`, `-PackagesDirectory` and `-Verbosity` from
     the inputs.
4. `pack`:
   - Run `nuget pack <file> -NonInteractive` for each match of `packagesToPack`, with
     `-OutputDirectory packDestination`, `-Properties Configuration=<configuration>;<buildProperties>`,
     `-Symbols`, `-Tool`, `-BasePath` and `-Verbosity` from the inputs. A `$(BuildConfiguration)`
     that no variable sets is left out.
   - Set the version with `-Version` from `versioningScheme`: `byPrereleaseNumber` builds
     `majorVersion.minorVersion.patchVersion-ci-<yyyyMMdd-HHmmss>` in `packTimezone`;
     `byEnvVar` reads the environment variable or pipeline variable `versionEnvVar`;
     `byBuildNumber` takes the first `X.Y.Z` or `X.Y.Z.W` in `$(Build.BuildNumber)`. A run
     number that holds no version, or an unset variable, fails the task.
   - `includeReferencedProjects` adds `-IncludeReferencedProjects` only with
     `versioningScheme: off`.
5. `push`:
   - The target is the `publishPlatformFeed` connection (`nuGetFeedType: internal`) or the
     `publishFeedCredentials` connection (`external`). Both work the same way.
   - Write a `NuGet.Config` whose one source, `push`, is the connection's URL, with its
     credentials in the environment as in step 2.
   - Run `nuget push <package> -Source push -ApiKey <key> -ConfigFile <file> -NonInteractive`
     for each match of `packagesToPush`. The key is a stand-in, and NuGet authenticates with the
     credentials from the environment. Only a push to nuget.org sends the connection's token as the
     key, because nuget.org reads it from there; other users of the machine can then see it in the
     process list while the push runs (TD-226).
   - `allowPackageConflicts: true` adds `-SkipDuplicate`. `requestTimeout` adds `-Timeout`,
     capped at 600 seconds.
6. `custom`: run `nuget <arguments>`. It gets no feed credentials of its own; a
   `NuGetFeedAuth@1` step earlier in the job provides them.
7. Every file runs, also after one fails, and a non-zero exit code from any `nuget` call fails
   the task.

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
