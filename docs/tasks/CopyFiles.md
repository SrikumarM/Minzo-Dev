# CopyFiles@1

> Status: design specification (Phase A). Not implemented yet.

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

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `sourceFolder` | filePath | TBD | — | TBD | Folder the patterns are matched against. |
| `contents` | multiLine | `**` | minimatch patterns, one per line. A line that starts with `!` excludes. | No | Files to copy. |
| `targetFolder` | filePath | — | — | Yes | Destination folder. |
| `cleanTargetFolder` | boolean | TBD | `true`, `false` | No | Delete everything in `targetFolder` before copying. |
| `overWrite` | boolean | TBD | `true`, `false` | No | Replace files that already exist in `targetFolder`. |
| `flattenFolders` | boolean | TBD | `true`, `false` | No | Copy every file straight into `targetFolder`, without its relative folder path. |
| `preserveTimestamp` | boolean | TBD | `true`, `false` | No | Keep each source file's modification time on the copy. |
| `ignoreMakeDirErrors` | boolean | TBD | `true`, `false` | No | Continue when creating a target folder fails. |
| `retryCount` | int | `0` | `0` or more | No | Extra attempts for a file copy that fails. |
| `delayBetweenRetries` | int | `1000` | `0` or more | No | Wait between attempts, in milliseconds. |
| `failOnEmpty` | boolean | `false` | `true`, `false` | No | Fail the task when no file matches. |

## Outputs

None.

## Behaviour

1. Match `contents` against the files under `sourceFolder`. Lines that start with `!`
   remove files from the match.
2. No file matches:
   - `failOnEmpty: false`: the task succeeds and copies nothing.
   - `failOnEmpty: true`: the task fails.
3. With `cleanTargetFolder: true`, delete the contents of `targetFolder`.
4. Create the target folders. With `ignoreMakeDirErrors: true`, a folder that cannot be
   created does not stop the task by itself.
5. Copy each matched file:
   - It keeps its path relative to `sourceFolder`, unless `flattenFolders: true`. How
     flattening handles two files with the same name: TBD.
   - A file that already exists in the target is replaced when `overWrite: true`. Behaviour
     when `overWrite: false`: TBD.
   - With `preserveTimestamp: true`, the copy keeps the source modification time.
6. A copy that fails is tried again up to `retryCount` times, with `delayBetweenRetries`
   milliseconds between attempts.
7. The task fails when a file still cannot be copied after its retries. Otherwise it succeeds.

## Examples

Stage published output, without source maps:

```yaml
steps:
  - task: CopyFiles@1
    displayName: Stage site
    inputs:
      sourceFolder: $(Build.BinariesDirectory)/site
      contents: |
        **
        !**/*.map
        !**/*.pdb
      targetFolder: $(Build.ArtifactStagingDirectory)/site
      cleanTargetFolder: true
```

Collect config files into one folder, and fail when none exist:

```yaml
steps:
  - task: CopyFiles@1
    inputs:
      sourceFolder: $(Build.SourcesDirectory)/deploy
      contents: '**/*.config'
      targetFolder: $(Build.ArtifactStagingDirectory)/config
      flattenFolders: true
      failOnEmpty: true
```

Copy to a network share that is sometimes busy:

```yaml
steps:
  - task: CopyFiles@1
    inputs:
      sourceFolder: $(Pipeline.Workspace)/drop
      contents: '*.zip'
      targetFolder: \\fileserver\releases\$(Build.BuildNumber)
      overWrite: true
      retryCount: 3
      delayBetweenRetries: 5000
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
