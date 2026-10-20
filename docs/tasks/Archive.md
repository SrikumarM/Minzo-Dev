# Archive@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Packs a folder or a single file into a zip or tar archive. Tar archives can be gzip-compressed.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent and needs no external archiver. |
| Pool | Agent pools. Not available in `pool: server`. |

Formats: `zip`, `tar`, and `tar` with gzip. The 7z and wim formats are not supported. bz2 and xz
compression come later.

## Inputs

`—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `rootFolderOrFile` | filePath | `$(Build.BinariesDirectory)` | — | No | Folder or file to archive. |
| `includeRootFolder` | boolean | `true` | `true`, `false` | No | Put the folder itself at the top of the archive. With `false`, its contents sit at the archive root. |
| `archiveType` | pickList | `zip` | `zip`, `tar` | No | Archive format. |
| `tarCompression` | pickList | `gz` | `gz`, `none` | No | Compression for `archiveType: tar`. |
| `archiveFile` | filePath | `$(Build.ArtifactStagingDirectory)/$(Build.BuildId).zip` | — | No | Path of the archive to create. |
| `replaceExistingArchive` | boolean | `true` | `true`, `false` | No | Replace an archive that already exists at `archiveFile`. |
| `verbose` | boolean | TBD | `true`, `false` | No | Log each file as it is added. |
| `quiet` | boolean | TBD | `true`, `false` | No | Keep the log to a summary. |

The default `archiveFile` ends in `.zip`. Set a matching name, such as `.tar.gz`, when you use
`archiveType: tar`.

## Outputs

None.

## Behaviour

1. Check that `rootFolderOrFile` exists. A missing source fails the task.
2. When `archiveFile` exists:
   - `replaceExistingArchive: true`: the old archive is deleted first.
   - `replaceExistingArchive: false`: TBD (add to the archive, or fail).
3. Write the archive in the chosen format. With `includeRootFolder: true`, every entry path
   starts with the source folder's name.
4. Log per file with `verbose: true`, or only a summary with `quiet: true`.
5. The task fails on any read or write error. Otherwise it succeeds.

## Examples

Zip a published site without its root folder (from the build template):

```yaml
steps:
  - task: Archive@1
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
  - task: Archive@1
    inputs:
      rootFolderOrFile: $(Build.BinariesDirectory)/orders-api
      archiveType: tar
      tarCompression: gz
      archiveFile: $(Build.ArtifactStagingDirectory)/orders-api-$(Build.BuildNumber).tar.gz
      quiet: true
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
