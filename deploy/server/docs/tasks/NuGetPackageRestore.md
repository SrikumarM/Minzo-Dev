# NuGetPackageRestore@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `NuGetCli@1` with `command: restore` instead.

## Purpose

Restores the NuGet packages of a solution before a build, from one chosen feed and nuget.org, or
from the feeds in a `NuGet.config`.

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
| `solution` | — | filePath | `**/*.sln` | A path or glob | Yes | Solution, `packages.config` or `project.json` whose packages to restore. |
| `selectOrConfig` | — | pickList | `select` | `select` (feeds chosen here), `config` (feeds in my `NuGet.config`) | Yes | Where the restore feeds come from. |
| `feed` | — | string | — | One feed name | No. Shown when `selectOrConfig` = `select`. | Feed to put in the generated `NuGet.config`. The name must match a `package-feed` connection, which gives the URL and token. |
| `includeNuGetOrg` | — | boolean | `true` | `true`, `false` | No. Shown when `selectOrConfig` = `select`. | Also put the public nuget.org feed in the generated `NuGet.config`. |
| `nugetConfigPath` | — | filePath | — | — | No. Shown when `selectOrConfig` = `config`. | The repository's `NuGet.config` that lists the restore feeds. |
| `noCache` | — | boolean | `false` | `true`, `false` | No | Ignore the local package caches. Passed as `-NoCache`. |
| `packagesDirectory` | — | filePath | — | — | No | Folder to restore packages into. Empty means a `packages/` folder next to the solution. Passed as `-PackagesDirectory`. |
| `verbosity` | — | pickList | `Detailed` | `-`, `Quiet`, `Normal`, `Detailed` | No | How much NuGet writes to the log. |

## Outputs

None.

## Behaviour

1. `selectOrConfig: select`: generate a temporary `NuGet.config` with `feed` and its token,
   plus nuget.org when `includeNuGetOrg: true`.
2. `selectOrConfig: config`: use `nugetConfigPath`. Credentials for the feeds in it come from
   `NuGetFeedAuth@1`, run earlier in the job.
3. For each match of `solution`, run `nuget restore` with `noCache`, `packagesDirectory` and
   `verbosity`.
4. A non-zero exit code from `nuget.exe` fails the task.

## Examples

```yaml
steps:
  - task: NuGetPackageRestore@1
    inputs:
      solution: src/Legacy.sln
      selectOrConfig: select
      feed: nuget-internal
      includeNuGetOrg: false
```

## Migrating

See [task-map](../migration/task-map.md).
