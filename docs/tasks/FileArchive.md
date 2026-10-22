# FileArchive@1

> Status: implemented in milestone M12.

> Tier: T1. Implemented in v1.

## Purpose

Packs a folder or a single file into one archive file. v1 writes zip and tar archives, and
tar archives can be gzip-compressed.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent and needs no external archiver. |
| Pool | Agent pools. Not available in `pool: server`. |

Formats in v1: `zip`, `tar`, and `tar` with gzip. The `7z` and `wim` archive types, and the
`bz2` and `xz` tar compressions, are listed below so that existing pipelines keep their
values. Using one of them in v1 is a compile error.

## Inputs

`—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `rootFolderOrFile` | — | filePath | `$(Build.BinariesDirectory)` | — | Yes | Folder or file to pack. A folder is packed with everything under it. |
| `includeRootFolder` | — | boolean | `true` | `true`, `false` | No | Start every entry path with the folder's own name. With `false`, the folder's contents sit at the top of the archive. |
| `archiveType` | — | pickList | `zip` | `zip`, `7z` (not supported in v1, compile error), `tar`, `wim` (not supported in v1, compile error) | Yes | Archive format. `zip` also covers zip-based files such as `.jar` and `.war`; name the file accordingly. |
| `sevenZipCompression` | — | pickList | `normal` | `ultra`, `maximum`, `normal`, `fast`, `fastest`, `none` | No. Shown when `archiveType` = `7z`. | Compression level for a 7z archive. Not supported in v1, because `7z` is not: setting it is a compile error. |
| `tarCompression` | — | pickList | `gz` | `gz`, `bz2` (not supported in v1, compile error), `xz` (not supported in v1, compile error), `none` | No. Shown when `archiveType` = `tar`. | Compression applied to a tar archive. `none` writes a plain `.tar`. |
| `archiveFile` | — | filePath | `$(Build.ArtifactStagingDirectory)/$(Build.BuildId).zip` | — | Yes | Path of the archive to write. |
| `replaceExistingArchive` | — | boolean | `true` | `true`, `false` | No | Delete an archive that already exists at `archiveFile` first. With `false`, add the files to that archive instead. |
| `verbose` | — | boolean | `false` | `true`, `false` | No | Log every file as it is added. Wins over `quiet`. |
| `quiet` | — | boolean | `false` | `true`, `false` | No | Log only a summary. |

The default `archiveFile` ends in `.zip`. Set a matching name, such as `.tar.gz`, when you use
`archiveType: tar`.

## Outputs

None.

## Behaviour

1. At compile time, reject `archiveType: 7z`, `archiveType: wim`, `tarCompression: bz2`,
   `tarCompression: xz`, and any `sevenZipCompression` value.
2. Check that `rootFolderOrFile` exists. A missing source fails the task.
3. When `archiveFile` exists:
   - `replaceExistingArchive: true`: the old archive is deleted first.
   - `replaceExistingArchive: false`: the files are added to it. Only zip and uncompressed tar
     archives can take new files. Adding to a compressed tar fails the task. The task writes a
     new archive that holds the old entries, except those a new file of the same name
     replaces, and then the new files.
4. Write the archive in the chosen format, to a temporary file that is renamed over
   `archiveFile` when it is complete, so a failed task never leaves half an archive. With
   `includeRootFolder: true`, every entry path starts with the source folder's name. Every
   file is found before writing starts, and an `archiveFile` inside the source folder is not
   packed into itself. A file link is packed as its content; a folder link is skipped and
   logged.
5. Log every file with `verbose: true`, or only a summary with `quiet: true`. When both are
   set, `verbose` wins.
6. The task fails on any read or write error. Otherwise it succeeds.

## Examples

Zip a published site without its root folder (from the build template):

```yaml
steps:
  - task: FileArchive@1
    displayName: Zip site
    inputs:
      rootFolderOrFile: $(Build.ArtifactStagingDirectory)/site
      includeRootFolder: false
      archiveType: zip
      archiveFile: $(Build.ArtifactStagingDirectory)/pkg/MyProdDotNetApp.zip
```

A gzip tarball of a Linux build:

```yaml
steps:
  - task: FileArchive@1
    inputs:
      rootFolderOrFile: $(Build.BinariesDirectory)/orders-api
      archiveType: tar
      tarCompression: gz
      archiveFile: $(Build.ArtifactStagingDirectory)/orders-api-$(Build.BuildNumber).tar.gz
      quiet: true
```

## Migrating

See [task-map](../migration/task-map.md).
