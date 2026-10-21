# FileCopy@1

> Status: design specification (Phase A). Not implemented yet.

> Tier: T1. Implemented in v1.

## Purpose

Copies the files under a source folder that match a set of glob patterns into a target folder.
By default it succeeds when no file matches; set `failOnEmpty` to make that an error.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SourceFolder` | — | filePath | — | — | No | Folder the patterns are matched against. Empty means `$(Build.SourcesDirectory)`. |
| `Contents` | — | multiLine | `**` | minimatch patterns, one per line. A line that starts with `!` excludes. | Yes | Files to copy. Patterns match file paths only, so write `**/bin/**` rather than `**/bin`. Wrap a glob character in `[]` to match it literally. |
| `TargetFolder` | — | string | — | A local path or a UNC path | Yes | Destination folder. |
| `CleanTargetFolder` | — | boolean | `false` | `true`, `false` | No | Delete everything in `TargetFolder` before copying. |
| `OverWrite` | — | boolean | `false` | `true`, `false` | No | Replace files that already exist in `TargetFolder`. |
| `flattenFolders` | — | boolean | `false` | `true`, `false` | No | Copy every file straight into `TargetFolder`, without its relative folder path. |
| `preserveTimestamp` | — | boolean | `false` | `true`, `false` | No | Give each copy the modification time of its source file. |
| `retryCount` | — | string | `0` | A whole number, `0` or more | No | Extra attempts for a file copy that fails, for example on a busy network share. |
| `delayBetweenRetries` | — | string | `1000` | A whole number, `0` or more | No | Wait between attempts, in milliseconds. |
| `ignoreMakeDirErrors` | — | boolean | `false` | `true`, `false` | No | Continue when creating a target folder fails, for example because a parallel job created it first. |
| `failOnEmpty` | — | boolean | `false` | `true`, `false` | No | *Extension.* Fail the task when no file matches. |

## Outputs

None.

## Behaviour

1. Match `Contents` against the files under `SourceFolder`, or under
   `$(Build.SourcesDirectory)` when `SourceFolder` is empty. Lines that start with `!` remove
   files from the match.
2. No file matches:
   - `failOnEmpty: false`: the task succeeds and copies nothing.
   - `failOnEmpty: true`: the task fails.
3. With `CleanTargetFolder: true`, delete the contents of `TargetFolder`.
4. Create the target folders. With `ignoreMakeDirErrors: true`, a folder that cannot be
   created does not stop the task by itself.
5. Copy each matched file:
   - It keeps its path relative to `SourceFolder`, unless `flattenFolders: true`. How
     flattening handles two files with the same name: TBD.
   - A file that already exists in the target is replaced when `OverWrite: true`. With
     `OverWrite: false` it is left as it is, and the task logs that it skipped the file.
   - With `preserveTimestamp: true`, the copy keeps the source modification time.
6. A copy that fails is tried again up to `retryCount` times, with `delayBetweenRetries`
   milliseconds between attempts.
7. The task fails when a file still cannot be copied after its retries. Otherwise it succeeds.

Input names match case-insensitively, so `sourceFolder` and `SourceFolder` are the same input.

## Examples

Stage published output, without source maps:

```yaml
steps:
  - task: FileCopy@1
    displayName: Stage site
    inputs:
      SourceFolder: $(Build.BinariesDirectory)/site
      Contents: |
        **
        !**/*.map
        !**/*.pdb
      TargetFolder: $(Build.ArtifactStagingDirectory)/site
      CleanTargetFolder: true
```

Collect config files into one folder, and fail when none exist:

```yaml
steps:
  - task: FileCopy@1
    inputs:
      SourceFolder: $(Build.SourcesDirectory)/deploy
      Contents: '**/*.config'
      TargetFolder: $(Build.ArtifactStagingDirectory)/config
      flattenFolders: true
      failOnEmpty: true
```

Copy to a network share that is sometimes busy:

```yaml
steps:
  - task: FileCopy@1
    inputs:
      SourceFolder: $(Pipeline.Workspace)/drop
      Contents: '*.zip'
      TargetFolder: \\fileserver\releases\$(Build.BuildNumber)
      OverWrite: true
      retryCount: '3'
      delayBetweenRetries: '5000'
```

## Migrating

See [task-map](../migration/task-map.md).
