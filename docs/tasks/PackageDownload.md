# PackageDownload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> Needs a platform package feed, which the platform does not have yet. Backlog.

## Purpose

Downloads one version of a package from a platform package feed onto the agent, and unpacks
it when asked.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A platform package feed service. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packageType` | — | pickList | `nuget` | `maven`, `npm`, `nuget`, `pypi`, `upack`, `cargo` | Yes | Package format. `upack` is a generic package of any files. |
| `feed` | — | string | — | `<feed>`, or `<project>/<feed>` for a project-scoped feed | Yes | Feed to read from, by name or id. A name breaks when the feed or project is renamed. |
| `view` | — | string | — | — | No | Feed view. Only versions promoted to that view count. |
| `definition` | — | string | — | — | Yes | Package to download, by name or id. |
| `version` | — | string | — | A version, `latest`, or `*` for `upack` | Yes | Version to download. `latest` takes the newest version at run time. |
| `files` | — | multiLine | `**` | minimatch patterns, one per line | No. Shown when `packageType` = `maven`, `pypi` or `upack` | Files of the package to download. |
| `extract` | — | boolean | `true` | `true`, `false` | No. Shown when `packageType` = `nuget` or `npm` | Unpack the package into the destination folder. |
| `downloadPath` | — | filePath | `$(System.ArtifactsDirectory)` | — | Yes | Folder on the agent that receives the package. |

## Outputs

None.

## Behaviour

1. The agent asks the feed service for `definition` at `version`, limited to `view` when set.
2. Maven, PyPI and upack packages: the agent downloads the files that match `files`.
3. NuGet and npm packages: the agent downloads the package archive. With `extract: true` it
   unpacks the contents into `downloadPath`. Whether the archive is kept next to them: TBD.
4. The task fails when the feed, package or version does not exist, or the job may not read
   the feed.

`System.ArtifactsDirectory` is not yet in the platform's variable list: TBD.

## Examples

```yaml
steps:
  - task: PackageDownload@1
    inputs:
      packageType: nuget
      feed: platform/internal
      definition: Acme.Orders.Contracts
      version: 2.3.0
      downloadPath: $(Pipeline.Workspace)/packages
```

## Migrating

See [task-map](../migration/task-map.md).
