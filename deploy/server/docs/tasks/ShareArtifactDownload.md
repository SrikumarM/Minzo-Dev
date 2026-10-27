# ShareArtifactDownload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

## Purpose

Copies an artifact that an earlier process left on a file share, such as `\\fileserver\drop`,
onto the agent. The platform's own artifacts live in object storage; use `ArtifactDownload@1`
for those.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | The agent's service account can read the share. On Linux the share is a mounted folder. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `filesharePath` | — | string | — | A UNC path or a mounted folder | Yes | Share folder that holds the artifact folders, for example `\\fileserver\drops`. |
| `artifactName` | — | string | — | — | Yes | Name of the artifact folder on the share, for example `drop`. |
| `itemPattern` | — | multiLine | `**` | minimatch patterns, one per line | No | Files to copy from the artifact. `**` copies all of it. |
| `downloadPath` | — | filePath | `$(System.ArtifactsDirectory)` | — | Yes | Folder on the agent that receives the files. |
| `parallelizationLimit` | — | string | `8` | `1` or more | No | Number of files copied at the same time. |

## Outputs

None.

## Behaviour

1. The agent reads `<filesharePath>/<artifactName>`. A missing folder fails the task.
2. The agent keeps the files that match `itemPattern`.
3. The agent copies them to `<downloadPath>/<artifactName>`, keeping their relative paths, with
   at most `parallelizationLimit` copies running at once.
4. A file that cannot be copied fails the task. There is no sha256 check: a share has no stored
   hash.

`System.ArtifactsDirectory` is not yet in the platform's variable list: TBD.

## Examples

```yaml
pool:
  name: windows-builds
steps:
  - task: ShareArtifactDownload@1
    inputs:
      filesharePath: \\fileserver\drops\legacy-app\20261020.3
      artifactName: drop
      itemPattern: '**/*.zip'
      downloadPath: $(Pipeline.Workspace)
```

## Migrating

See [task-map](../migration/task-map.md).
