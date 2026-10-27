# NuGetFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Sets up NuGet tooling on the agent to authenticate against private NuGet feeds for the rest of
the job. It installs a NuGet credential-provider plugin and hands it the feed credentials.
`nuget`, `dotnet` and MSBuild restores in later steps then work without a stored password.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. |
| Tool versions | nuget.exe 4.8.5385 or later, .NET SDK 6 or later, or MSBuild 15.8.166.59604 or later. Older tools ignore the plugin. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No. Shown when `nuGetServiceConnections` is empty. | A single connection whose token the task gives to the feed in `feedUrl`. Needs `feedUrl`. When it is set, the other credential inputs are ignored. |
| `feedUrl` | — | string | — | A NuGet v3 service index URL | No. Shown when `feedConnection` is not empty. | Feed that gets the `feedConnection` token, for example `https://feeds.example.internal/nuget/shared/v3/index.json`. Needs `feedConnection`. Cannot be combined with `nuGetServiceConnections`. |
| `forceReinstallCredentialProvider` | — | boolean | `false` | `true`, `false` | No | Replace a credential-provider plugin that is already in the user profile with the one the task ships. This can move the plugin up or down a version. |
| `nuGetServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Connections to NuGet feeds. Each brings its own feed URL and token. |

## Outputs

None.

## Behaviour

1. Install the credential-provider plugin into the agent user's NuGet plugin folder:
   - Skip this when a plugin is already there, unless `forceReinstallCredentialProvider:
     true`.
   - Which plugin the platform ships, and from where: TBD.
2. Build the list of feeds and tokens:
   - With `feedConnection` and `feedUrl` set: that one feed, with the `feedConnection`
     token. Nothing else is configured.
   - Otherwise: each connection in `nuGetServiceConnections`, with its URL and token.
3. Pass the list to the plugin through a secret job variable. The variable name and the JSON
   shape: TBD. The secret masker hides the tokens in the log.
4. Later steps that call `nuget`, `dotnet` or MSBuild ask the plugin for credentials. The feed
   URLs in their `NuGet.config` must match the URLs from step 2.
5. The task writes no token into any `NuGet.config` file.
6. Running the task again in the same job: TBD (replace or merge the list).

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
