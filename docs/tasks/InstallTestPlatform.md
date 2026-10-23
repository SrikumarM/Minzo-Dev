# InstallTestPlatform@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Installs the .NET test platform package, the console test runner and its data collectors, so
`TestPlatformRun@1` can run tests on an agent that has no IDE installed.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

The installed runner is visible to later steps in the same job. It does not add an agent
capability, so a job demand cannot depend on it.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packageFeedSelector` | — | pickList | `nugetOrg` | `nugetOrg`, `customFeed`, `netShare` | Yes | Where the package comes from: the public NuGet gallery, another NuGet feed, or a `.nupkg` file on a network share. |
| `versionSelector` | — | pickList | `latestPreRelease` | `latestPreRelease`, `latestStable`, `specificVersion` | Required when `packageFeedSelector` = `nugetOrg` or `packageFeedSelector` = `customFeed`. Shown under the same condition. | Which version to install: the newest, pre-releases included; the newest stable; or the one in `testPlatformVersion`. |
| `testPlatformVersion` | — | string | — | A package version published on the feed | Required when `versionSelector` = `specificVersion`. Shown under the same condition. | Exact package version to install. |
| `customFeed` | — | string | — | URL of a NuGet v3 feed | Required when `packageFeedSelector` = `customFeed`. Shown under the same condition. | Feed that holds the test platform package. Public and private feeds both work. |
| `username` | — | string | — | — | No. Shown when `packageFeedSelector` = `customFeed`. | User name for `customFeed`. Not needed when `password` is a personal access token. |
| `password` | — | string | — | — | No. Shown when `packageFeedSelector` = `customFeed`. | Password or personal access token for `customFeed`. Pass it from a secret variable. |
| `netShare` | — | string | — | A UNC path to a `.nupkg` file | Required when `packageFeedSelector` = `netShare`. Shown under the same condition. | Full path of a test platform package that someone downloaded and placed on a share the agent can read. |

## Outputs

None.

## Behaviour

1. Work out the package version:
   - `nugetOrg` or `customFeed` with `latestPreRelease` or `latestStable`: ask the feed for its
     newest matching version. With `customFeed`, send `username` and `password` when they are
     set.
   - `specificVersion`: use `testPlatformVersion`.
   - `netShare`: use the version in the package file name.
2. Reuse a complete copy of that version from the tool cache under `$(Agent.ToolsDirectory)`
   when there is one.
3. Otherwise get the package. For `nugetOrg`, the agent takes it from the server's externals
   mirror when the mirror holds it, and from the public gallery otherwise. For `customFeed` it
   downloads from the feed. For `netShare` it copies the file from the share.
4. Extract the package into the tool cache and mark the folder complete.
5. Record the runner's location for later `TestPlatformRun@1` steps in the job. How the
   location is passed, for example a job variable: TBD.
6. The task fails when no version matches, when the feed rejects the credentials, or when the
   package cannot be read.

## Examples

```yaml
steps:
  - task: InstallTestPlatform@1
    inputs:
      packageFeedSelector: nugetOrg
      versionSelector: latestStable
```

Pin a version from an internal feed:

```yaml
steps:
  - task: InstallTestPlatform@1
    inputs:
      packageFeedSelector: customFeed
      customFeed: https://nuget.example.internal/v3/index.json
      versionSelector: specificVersion
      testPlatformVersion: 17.11.1
      username: build-bot
      password: $(feedToken)
```

## Migrating

See [task-map](../migration/task-map.md).
