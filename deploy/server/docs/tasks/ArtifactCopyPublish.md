# ArtifactCopyPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source: spec only, not planned.

> Kept for completeness. Use `FileCopy@1` followed by `ArtifactPublish@1` instead.

## Purpose

Copies matching files into the staging folder, then publishes them in one step: either to the
platform's artifact store or to a file share.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `CopyRoot` | — | filePath | — | — | No | Folder the patterns are matched against. Empty means `$(Build.SourcesDirectory)`. Use `$(Agent.BuildDirectory)` for output outside the sources folder. |
| `Contents` | — | multiLine | — | minimatch patterns, one per line | Yes | Files to copy, for example `**\bin`. |
| `ArtifactName` | — | string | — | — | Yes | Name of the artifact to create. |
| `ArtifactType` | — | pickList | — | `Container`, `FilePath` | Yes | `Container`: the platform's artifact store. `FilePath`: a file share that the agent can reach. |
| `TargetPath` | — | string | `\\my\share\$(Build.DefinitionName)\$(Build.BuildNumber)` | A UNC or local folder path | No. Shown when `ArtifactType` = `FilePath` | Share folder to copy the artifact into. |

## Outputs

None.

## Behaviour

1. The agent copies the files under `CopyRoot` that match `Contents` into
   `$(Build.ArtifactStagingDirectory)`. It strips the longest folder prefix that all matched
   paths share.
2. `ArtifactType: Container`: the agent publishes the staged files as `ArtifactName`, with the
   same tar.gz, presigned-URL and sha256 flow as `ArtifactPublish@1`.
3. `ArtifactType: FilePath`: the agent copies the staged files to
   `<TargetPath>/<ArtifactName>`.
4. The task fails when an artifact of that name already exists in the run, or when a copy
   fails. Behaviour when no file matches: TBD.

Some patterns behave differently than in `FileCopy@1`, and the prefix stripping in step 1 can
surprise. Those are reasons to use the replacement.

## Examples

```yaml
steps:
  - task: ArtifactCopyPublish@1
    inputs:
      CopyRoot: $(Build.BinariesDirectory)
      Contents: '**/*.zip'
      ArtifactName: drop
      ArtifactType: Container
```

## Migrating

See [task-map](../migration/task-map.md).
