# FileCopy@1

> Status: implemented in milestone M12.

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

| Output | Description |
|---|---|
| `changed` | *Extension.* `true` when the task copied a file or emptied or created `TargetFolder`, otherwise `false`. Read it as `$(<stepName>.changed)`. |

## Behaviour

1. Match `Contents` against the files under `SourceFolder`, or under
   `$(Build.SourcesDirectory)` when `SourceFolder` is empty. Lines apply in order, and a line
   that starts with `!` removes files that earlier lines matched. `\` reads as `/`, so
   Windows-style patterns work on every agent; a Windows agent ignores case. `*` and `?` match
   names that start with `.` too. Every match is found before the first copy, so a
   `TargetFolder` inside `SourceFolder` is not copied into itself. Folder links are not
   followed; a file link is copied as its content. A pattern that matches a file outside
   `SourceFolder`, such as `../**`, fails the task before anything is deleted or copied.
2. No file matches:
   - `failOnEmpty: false`: the task succeeds and copies nothing.
   - `failOnEmpty: true`: the task fails.
3. With `CleanTargetFolder: true`, delete the contents of `TargetFolder`. The task refuses to
   empty a drive or share root, `Pipeline.Workspace`, `Build.SourcesDirectory`, or a folder that
   holds one of them, such as the agent's work folder.
4. Create the target folders. With `ignoreMakeDirErrors: true`, a folder that cannot be
   created does not stop the task by itself.
5. Copy each matched file:
   - It keeps its path relative to `SourceFolder`, unless `flattenFolders: true`. Files are
     copied in sorted path order, so when flattening puts two files of one name in one place,
     the later file is treated like any existing target: skipped and logged with
     `OverWrite: false`, written over the earlier one with `OverWrite: true`.
   - A file that already exists in the target is replaced when `OverWrite: true`, even when it
     is read-only, unless it has the same content: a target file of the same size and the
     same SHA-256 as its source is left as it is, modification time included, and logged.
     Sizes are compared first, so only files of the same size are read. With
     `OverWrite: false` it is left as it is, and the task logs that it skipped the file.
   - With `preserveTimestamp: true`, the copy keeps the source modification time. A file
     skipped for its same content keeps its own time.
   - The last log line counts the files copied, the files skipped for their same content and
     the files skipped because `OverWrite` is `false`.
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
