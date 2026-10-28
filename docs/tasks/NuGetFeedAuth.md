# NuGetFeedAuth@1

> Status: implemented after v1, in the fourth Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Gives the NuGet tooling of the rest of the job credentials for private NuGet feeds. `nuget`,
`dotnet` and MSBuild restores in later steps then reach those feeds without a stored password.
The task installs no credential-provider plugin: it sets the environment variables that NuGet
itself reads credentials from.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. |
| Tool versions | Tools that read NuGet source credentials from `NuGetPackageSourceCredentials_<source name>` environment variables: current `nuget.exe`, .NET SDK and MSBuild releases. Older tools ignore them. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No. Shown when `nuGetServiceConnections` is empty. | A single connection whose token the task gives to the feed in `feedUrl`. Needs `feedUrl`. Cannot be combined with `nuGetServiceConnections`. |
| `feedUrl` | — | string | — | A NuGet v3 service index URL | No. Shown when `feedConnection` is not empty. | Feed that gets the `feedConnection` token, for example `https://feeds.example.internal/nuget/shared/v3/index.json`. Needs `feedConnection`. Cannot be combined with `nuGetServiceConnections`. |
| `forceReinstallCredentialProvider` | — | boolean | `false` | `true`, `false` | No | Accepted so that migrated pipelines compile, and has no effect: the task installs no plugin. |
| `nuGetServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Connections to NuGet feeds. Each brings its own feed URL and credentials. |

## Outputs

None.

## Behaviour

1. Build the list of feeds:
   - With `feedConnection` and `feedUrl` set: that one feed, at `feedUrl`, with the
     `feedConnection` credentials. Setting only one of the two, or `feedConnection` together
     with `nuGetServiceConnections`, fails the task.
   - Otherwise: each connection in `nuGetServiceConnections`, at its own URL.
2. NuGet files credentials by source *name*, the `key` of a `<packageSources>` entry. For each
   feed, the task takes as names:
   - the connection's name;
   - the key of every source whose URL is the feed's URL (ignoring case and a trailing `/`) in
     a `NuGet.Config` under `Build.SourcesDirectory`. Run the task after checkout, so the files
     are there.
3. For each name it sets the environment variable `NuGetPackageSourceCredentials_<name>` to
   `Username=<user>;Password=<password>` for the later steps of the job. A token feed sends
   the user name `token` and the token as the password. The variable keeps its letter case,
   unlike a pipeline variable, because NuGet reads it by exact name on Linux and macOS. A
   name such as `nuget-internal` is not a shell identifier: bash and PowerShell pass it on to
   the tools they start, but `sh` on Debian and Ubuntu (dash) drops it. Call `dotnet` or
   `nuget` from a `bash` or `pwsh` step, or name the source with letters, digits and `_` only.
4. Later steps that call `nuget`, `dotnet` or MSBuild read the variables. A source defined
   anywhere else, such as a `NuGet.Config` written later or in the agent user's profile, must
   be named after the connection to get its credentials.
5. The task writes no token into any file. The variables end with the job; the secret masker
   hides the tokens in the log. Every later step, script steps too, can read them, as with
   any credential a job holds.
6. Running the task again in the same job adds to the earlier variables. A source name set
   again takes the newer credentials.

## Examples

Authenticate two feeds, then restore with the dotnet CLI:

```yaml
steps:
  - task: NuGetFeedAuth@1
    inputs:
      nuGetServiceConnections: nuget-internal,nuget-partner
  - script: dotnet restore src/Orders.sln
```

Use one connection for a single feed URL:

```yaml
steps:
  - task: NuGetFeedAuth@1
    inputs:
      feedConnection: nuget-shared
      feedUrl: https://feeds.example.internal/nuget/shared/v3/index.json
  - script: dotnet build src/Orders.sln -c Release
```

## Migrating

See [task-map](../migration/task-map.md).
