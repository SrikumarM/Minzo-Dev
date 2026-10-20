# Extract@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Extracts zip, tar and gzip-compressed tar archives that match a set of patterns into one
destination folder.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent and needs no external archiver. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `archiveFilePatterns` | multiLine | `**/*.zip` | minimatch patterns, one per line | No | Archives to extract. The folder the patterns are relative to: TBD. |
| `destinationFolder` | filePath | — | — | Yes | Folder to extract into. |
| `cleanDestinationFolder` | boolean | `true` | `true`, `false` | No | Delete the contents of `destinationFolder` first. |
| `overwriteExistingFiles` | boolean | `false` | `true`, `false` | No | Replace files that already exist in `destinationFolder`. |

## Outputs

None.

## Behaviour

1. Find the archives that match `archiveFilePatterns`. How the task handles zero matches: TBD.
2. With `cleanDestinationFolder: true`, delete the contents of `destinationFolder`.
3. Extract each archive into `destinationFolder`, in match order. The format comes from the
   file. Whether the task looks at the extension or at the file header: TBD.
4. A file that already exists is replaced when `overwriteExistingFiles: true`. Behaviour when
   it is `false`: TBD (skip or fail).
5. Handling of an archive entry whose path points outside `destinationFolder`: TBD.
6. The task fails on an unreadable or unsupported archive, or on a write error. Otherwise it
   succeeds.

## Examples

Unpack a downloaded package:

```yaml
steps:
  - download: current
    artifact: drop
  - task: Extract@1
    displayName: Unpack site
    inputs:
      archiveFilePatterns: $(Pipeline.Workspace)/drop/*.zip
      destinationFolder: $(Agent.TempDirectory)/site
```

Extract several tarballs on top of each other:

```yaml
steps:
  - task: Extract@1
    inputs:
      archiveFilePatterns: |
        $(Pipeline.Workspace)/bundle/base.tar.gz
        $(Pipeline.Workspace)/bundle/overlay-*.tar.gz
      destinationFolder: /opt/orders-api/releases/$(Build.BuildNumber)
      overwriteExistingFiles: true
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
