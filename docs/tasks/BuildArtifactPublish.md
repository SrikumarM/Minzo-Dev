# BuildArtifactPublish@1

> Status: implemented after v1, in the first Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).
>
> Tier: T2. Built after the v1 core.

## Purpose

Uploads a file or folder as a named artifact of the current run, with the input names of the
older build-artifact publish task. It writes to the same object storage, with the same
immutability rules, as [`ArtifactPublish@1`](ArtifactPublish.md). New pipelines should use
`ArtifactPublish@1` or the `publish` shorthand.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Credentials | None on the agent. The server hands out a presigned URL for each upload. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `PathtoPublish` | — | filePath | `$(Build.ArtifactStagingDirectory)` | An existing file or folder. No wildcards. | Yes | What to publish. An absolute path, or a path relative to the repository root. Macros are expanded. |
| `ArtifactName` | — | string | `drop` | Any name without `+`, `%`, `{` or `}`. Unique within the run. | Yes | Name of the artifact. |
| `publishLocation` | `ArtifactType` | pickList | `Container` | `Container`, `FilePath` | Yes | Where the artifact goes. `Container`: the platform's object storage. `FilePath`: a file share. Not supported (compile error). |
| `MaxArtifactSize` | — | string | `0` | `0` or a whole number of bytes | No | Largest artifact the task may publish, in bytes. `0` means no limit. |
| `TargetPath` | — | string | — | — | When `publishLocation` = `FilePath` | Share folder that would receive the files. Not supported (compile error), because `FilePath` is not. |
| `Parallel` | — | boolean | `false` | `true`, `false` | No. Shown when `publishLocation` = `FilePath` | Copy to the share with several threads. Not supported (compile error). |
| `ParallelCount` | — | string | `8` | `1` to `128` | No. Shown when `publishLocation` = `FilePath` and `Parallel` = `true` | Number of copy threads. Not supported (compile error). |
| `StoreAsTar` | — | boolean | `false` | `true`, `false` | No | Pack the files into a tar archive before upload, so Unix file modes survive. The platform uploads a folder as a tar.gz and a single file as it is, so this input changes nothing. |
| `FileCopyOptions` | — | string | — | — | No. Shown when `publishLocation` = `FilePath` | Extra options for the file-share copy tool. Not supported (compile error). |

## Outputs

None.

## Behaviour

1. The compiler rejects `publishLocation: FilePath`, and any of `TargetPath`, `Parallel`,
   `ParallelCount` or `FileCopyOptions`, with a compile error.
2. The agent uploads `PathtoPublish` with a presigned PUT URL: a single file as it is, a folder
   packed into a tar.gz stream, with its sha256. The steps are the same as in
   [`ArtifactPublish@1`](ArtifactPublish.md#behaviour).
3. With `MaxArtifactSize` above `0`, the task fails when the file, or the packed archive (the tar.gz
   that would be uploaded) of a folder, is larger, before anything is uploaded.
4. The server records the artifact in the same insert-only table as `ArtifactPublish@1`. A
   second publish of the same name in the run fails.
5. `ArtifactDownload@1` and `BuildArtifactDownload@1` both download the result.

The task fails when `PathtoPublish` does not exist, the name is not allowed or is already
used in the run, the size limit is exceeded, or the upload or its size check fails.

## Examples

Publish the staging folder under the default name `drop`:

```yaml
steps:
  - task: FileCopy@1
    inputs:
      contents: '_buildOutput/**'
      targetFolder: $(Build.ArtifactStagingDirectory)
  - task: BuildArtifactPublish@1
    inputs:
      PathtoPublish: $(Build.ArtifactStagingDirectory)
```

Publish reports with a size limit, using the alias:

```yaml
steps:
  - task: BuildArtifactPublish@1
    inputs:
      PathtoPublish: $(Build.ArtifactStagingDirectory)/reports
      ArtifactName: reports
      ArtifactType: Container
      MaxArtifactSize: '104857600'
```

## Migrating

See [task-map](../migration/task-map.md).
