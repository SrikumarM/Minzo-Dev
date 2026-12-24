# FileExtract@1

> Status: implemented in milestone M12.

> Tier: T1. Implemented in v1.

## Purpose

Extracts every archive that matches a set of patterns into one destination folder. v1 reads
zip, tar and gzip-compressed tar archives, and since the installer tasks
(ADR 0028) bzip2-compressed tar archives.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent and needs no external archiver. |
| Pool | Agent pools. Not available in `pool: server`. |

Formats: zip, tar, tar with gzip and tar with bz2. Archives in other formats, such as 7z, rar,
wim or tar with xz, fail the task when it reaches them.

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
   are used as they are. Patterns follow the same rules as in [FileCopy](FileCopy.md): lines
   apply in order and a `!` line removes earlier matches. When no archive matches, the task
   fails.
3. With `cleanDestinationFolder: true`, delete the contents of `destinationFolder`. The task
   refuses to empty a drive or share root, `Pipeline.Workspace`, `Build.SourcesDirectory`, or a
   folder that holds one of them, such as the agent's work folder.
4. Extract each archive into `destinationFolder`, in sorted path order. The task decides the
   format from the file header, not from the extension: zip, gzip (read as a gzip-compressed
   tar), bzip2 (read as a bzip2-compressed tar) or tar.
5. A file that already exists is replaced when `overwriteExistingFiles: true`. When it is
   `false`, the existing file is kept and the task logs that it skipped the entry.
6. An entry whose path would leave `destinationFolder`, such as `../../etc/passwd` or an
   absolute path, fails the task naming the entry, and nothing is written outside the folder.
   A zip entry's `\` reads as `/`. A link entry that points outside the folder, or any link
   entry on a Windows agent, fails the task too, as does an entry that is not a file, folder
   or link.
7. One archive may hold at most 1,000,000 entries and expand to at most 64 GiB; beyond that
   the task fails.
8. The task fails on an unreadable or unsupported archive, or on a write error. Otherwise it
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
