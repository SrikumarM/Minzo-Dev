# FileExtract@1

> Status: design specification (Phase A). Not implemented yet.

> Tier: T1. Implemented in v1.

## Purpose

Extracts every archive that matches a set of patterns into one destination folder. v1 reads
zip, tar and gzip-compressed tar archives.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent and needs no external archiver. |
| Pool | Agent pools. Not available in `pool: server`. |

Formats in v1: zip, tar, and tar with gzip. Archives in other formats, such as 7z, rar, wim,
tar with bz2 or tar with xz, fail the task when it reaches them.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `archiveFilePatterns` | — | multiLine | `**/*.zip` | minimatch patterns, one per line | Yes | Archives to extract. Relative patterns start at `$(Build.SourcesDirectory)`. The patterns match archive file paths, not folders or entries inside archives. |
| `destinationFolder` | — | filePath | — | — | Yes | Folder to extract into. |
| `cleanDestinationFolder` | — | boolean | `true` | `true`, `false` | No | Delete everything in `destinationFolder` before extracting. |
| `overwriteExistingFiles` | — | boolean | `false` | `true`, `false` | No | Replace files that already exist in `destinationFolder`. |
| `pathToSevenZipTool` | — | string | — | — | No | Path of an external 7z program to extract with. Not supported in v1, because the agent extracts with its own code: setting it is a compile error. |

## Outputs

None.

## Behaviour

1. At compile time, reject a non-empty `pathToSevenZipTool`.
2. Find the archives that match `archiveFilePatterns`. Relative patterns are matched from
   `$(Build.SourcesDirectory)`; absolute patterns, such as one under `$(Pipeline.Workspace)`,
   are used as they are. How the task handles zero matches: TBD.
3. With `cleanDestinationFolder: true`, delete the contents of `destinationFolder`.
4. Extract each archive into `destinationFolder`, in match order. Whether the task decides the
   format from the extension or from the file header: TBD.
5. A file that already exists is replaced when `overwriteExistingFiles: true`. Behaviour when
   it is `false`: TBD (skip or fail).
6. Handling of an archive entry whose path points outside `destinationFolder`: TBD.
7. The task fails on an unreadable or unsupported archive, or on a write error. Otherwise it
   succeeds.

## Examples

Unpack a downloaded package:

```yaml
steps:
  - download: current
    artifact: drop
  - task: FileExtract@1
    displayName: Unpack site
    inputs:
      archiveFilePatterns: $(Pipeline.Workspace)/drop/*.zip
      destinationFolder: $(Agent.TempDirectory)/site
```

Extract several tarballs on top of each other:

```yaml
steps:
  - task: FileExtract@1
    inputs:
      archiveFilePatterns: |
        $(Pipeline.Workspace)/bundle/base.tar.gz
        $(Pipeline.Workspace)/bundle/overlay-*.tar.gz
      destinationFolder: /opt/orders-api/releases/$(Build.BuildNumber)
      overwriteExistingFiles: true
```

## Migrating

See [task-map](../migration/task-map.md).
