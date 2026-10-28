# BuildArtifactDownload@1

> Status: implemented after v1, in the first Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Downloads artifacts of this run or of another pipeline's run, with the older input set and
folder layout that some pipelines expect. It reads the same artifact store as
`ArtifactDownload@1`, with the same presigned-URL and sha256 checks. New pipelines should use
`ArtifactDownload@1`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Credentials | None on the agent. The server hands out a presigned URL for each download. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `buildType` | — | pickList | `current` | `current`, `specific` | Yes | Download from this run, or from a chosen run of another pipeline. |
| `project` | — | string | — | — | When `buildType` = `specific` | Platform project that owns the other pipeline, by name or id. |
| `pipeline` | `definition` | string | — | — | When `buildType` = `specific` | Platform pipeline to download from, by name or id. |
| `specificBuildWithTriggering` | — | boolean | `false` | `true`, `false` | No. Shown when `buildType` = `specific` | When a run of `pipeline` triggered this run, use that run. Otherwise fall back to `buildVersionToDownload`. |
| `buildVersionToDownload` | — | pickList | `latest` | `latest`, `latestFromBranch`, `specific` | When `buildType` = `specific` | Rule that picks the run of `pipeline`. |
| `allowPartiallySucceededBuilds` | — | boolean | `false` | `true`, `false` | No. Shown when `buildType` = `specific` and `buildVersionToDownload` != `specific` | Also accept runs that ended SucceededWithIssues. |
| `branchName` | — | string | `refs/heads/master` | — | When `buildType` = `specific` and `buildVersionToDownload` = `latestFromBranch` | Branch or ref to take the newest run from. |
| `buildId` | — | string | — | — | When `buildType` = `specific` and `buildVersionToDownload` = `specific` | Id of the run to download from. |
| `tags` | — | string | — | Comma-separated tags | No. Shown when `buildType` = `specific` and `buildVersionToDownload` != `specific` | Only runs that carry these tags count. |
| `downloadType` | — | pickList | `single` | `single`, `specific` | Yes | `single`: one artifact, named in `artifactName`. `specific`: files across all artifacts of the run, chosen by `itemPattern`. |
| `artifactName` | — | string | — | — | When `downloadType` = `single` | Artifact to download. |
| `itemPattern` | — | multiLine | `**` | minimatch patterns, one per line | No | Files to download. With `downloadType: specific`, paths start with the artifact name, so `drop/**` selects all of `drop`. |
| `downloadPath` | — | filePath | `$(System.ArtifactsDirectory)` | — | Yes | Folder on the agent that receives the artifacts. |
| `cleanDestinationFolder` | — | boolean | `false` | `true`, `false` | No | Empty `downloadPath` before the download. |
| `parallelizationLimit` | — | string | `8` | `1` or more | No | Number of files written at the same time. |
| `checkDownloadedFiles` | — | boolean | `false` | `true`, `false` | No | After extraction, check that every file is complete. |
| `retryDownloadCount` | — | string | `4` | `0` or more | No | Extra attempts for an artifact download that fails. |
| `extractTars` | — | boolean | — | `true`, `false` | No | Extract every `.tar` file found in the downloaded artifacts, for example to keep Unix file permissions. |

## Outputs

| Output | Description |
|---|---|
| `BuildNumber` | Id of the run the artifacts came from. Despite the name it holds the run id, as at the source. Read it as `$(<stepName>.BuildNumber)`. |

## Behaviour

1. Pick the source run by the same rules as `ArtifactDownload@1`: `current`, or a run of
   `pipeline` chosen by `specificBuildWithTriggering`, `buildVersionToDownload`, `tags` and
   `allowPartiallySucceededBuilds`.
2. With `cleanDestinationFolder: true`, empty `downloadPath`.
3. For each artifact, the agent asks the server for a presigned GET URL, downloads the tar.gz
   and checks its sha256 against the stored value. A mismatch fails the task and nothing is
   extracted. A failed download is tried again with the agent's own back-off, up to 5 attempts
   in all, as for `ArtifactDownload@1`; `retryDownloadCount` is accepted and not used.
4. The agent checks every entry of the archive, then extracts the files that match `itemPattern`
   into `<downloadPath>/<artifact>`, one file at a time; `parallelizationLimit` is accepted and
   not used.
5. Because every entry is checked before extraction, `checkDownloadedFiles` adds nothing.
   `extractTars: true` then unpacks each `.tar` file into the folder that holds it, overwriting
   files there, and keeps the `.tar`.
6. The task sets `BuildNumber`.

The redeploy rewrite treats `buildType: current` as it does for `ArtifactDownload@1`: both send
the same pick request, so a redeploy reads the original run. `System.ArtifactsDirectory` is the
job's staging folder, as `Build.ArtifactStagingDirectory` ([../variables.md](../variables.md)).

## Examples

Download one artifact of this run:

```yaml
steps:
  - task: BuildArtifactDownload@1
    inputs:
      artifactName: drop
      downloadPath: $(Pipeline.Workspace)
```

Download the configs of every artifact from the newest tagged main-branch run:

```yaml
steps:
  - task: BuildArtifactDownload@1
    inputs:
      buildType: specific
      project: platform
      definition: orders-api
      buildVersionToDownload: latestFromBranch
      branchName: refs/heads/main
      tags: release
      downloadType: specific
      itemPattern: '*/config/**'
      downloadPath: $(Pipeline.Workspace)/upstream
```

## Migrating

See [task-map](../migration/task-map.md).
