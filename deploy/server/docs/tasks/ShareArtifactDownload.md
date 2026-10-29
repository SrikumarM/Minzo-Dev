# ShareArtifactDownload@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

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
| `filesharePath` | — | string | — | A UNC path or an absolute folder | Yes | Share folder that holds the artifact folders, for example `\\fileserver\drops`, or `/mnt/drops` where the share is mounted on Linux. |
| `artifactName` | — | string | — | — | Yes | Name of the artifact folder on the share, for example `drop`. |
| `itemPattern` | — | multiLine | `**` | Patterns, one per line | No | Files to copy, as paths relative to the artifact folder. `**` copies all of it. The patterns work as in [`ArtifactDownload@1`](ArtifactDownload.md): `**` for any folders, `*` and `?` within a name, and a `!` line keeps what its pattern does not match. |
| `downloadPath` | — | filePath | `$(System.ArtifactsDirectory)` | — | Yes | Folder on the agent that receives the files. |
| `parallelizationLimit` | — | string | `8` | `1` or more | No | Most files copied at the same time. The agent copies one at a time ([TD-194](../tech-debt.md#register)). |

## Outputs

None.

## Behaviour

1. `filesharePath` must be a UNC path or an absolute folder; anything else fails the task. A
   Linux agent does not open UNC paths: mount the share and give the mounted folder.
   `artifactName` must be one folder name that follows the artifact name rules, so it cannot
   point outside `filesharePath`.
2. The agent reads `<filesharePath>/<artifactName>`. A missing folder, or a file in its place,
   fails the task.
3. It finds every file under that folder that `itemPattern` keeps before it copies any. A link,
   or on Windows a junction, is followed only when it points inside the artifact folder; one that
   points to a place outside it fails the task before anything is copied. A link to a folder inside the artifact is not
   walked, because that folder's files are copied from where they are.
4. It copies the files to `<downloadPath>/<artifactName>`, keeping their relative paths and
   replacing files of the same name. A relative `downloadPath` is taken under
   `System.DefaultWorkingDirectory`. It copies one file at a time, which stays within
   `parallelizationLimit` ([TD-194](../tech-debt.md#register)). No match copies nothing and is no error.
5. A file that cannot be copied fails the task. There is no sha256 check: a share has no stored
   hash.

`downloadPath` defaults to `System.ArtifactsDirectory` ([variables](../variables.md)).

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
