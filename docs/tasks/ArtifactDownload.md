# ArtifactDownload@1

> Status: design specification (Phase A). Not implemented yet.

> Tier: T1. Implemented in v1.

## Purpose

Downloads artifacts from the current run, from a pipeline resource, or from a chosen run of
another pipeline, and checks each one against its stored sha256. It is the task behind the
`download` shorthand and the automatic download in deployment jobs.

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
| `buildType` | `source` | pickList | `current` | `current`, `specific`, or (*extension*) a `resources.pipelines` alias | Yes | Where the artifacts come from: this run, a chosen run of another pipeline, or the run that a pipeline resource resolved. |
| `project` | — | string | — | — | When `buildType` = `specific` | Platform project that owns the other pipeline, by name or id. |
| `definition` | `pipeline` | string | — | — | When `buildType` = `specific` | Platform pipeline to download from, by name or id (its `System.DefinitionId`). |
| `specificBuildWithTriggering` | `preferTriggeringPipeline` | boolean | `false` | `true`, `false` | No. Shown when `buildType` = `specific` | When a run of `definition` triggered this run, use that run. Otherwise fall back to `buildVersionToDownload`. |
| `buildVersionToDownload` | `runVersion` | pickList | `latest` | `latest`, `latestFromBranch`, `specific` | When `buildType` = `specific` | Rule that picks the run of `definition`. |
| `branchName` | `runBranch` | string | `refs/heads/master` | — | When `buildType` = `specific` and `buildVersionToDownload` = `latestFromBranch` | Branch or ref to take the newest run from, for example `refs/heads/main`. |
| `pipelineId` | `runId`, `buildId` | string | — | — | When `buildType` = `specific` and `buildVersionToDownload` = `specific` | Id of the run to download from: the `Build.BuildId` of that run. |
| `tags` | — | string | — | Comma-separated tags | No. Shown when `buildType` = `specific` and `buildVersionToDownload` != `specific` | Only runs that carry these tags count. Untagged runs never match. |
| `allowPartiallySucceededBuilds` | — | boolean | `false` | `true`, `false` | No. Shown when `buildType` = `specific` and `buildVersionToDownload` != `specific` | Also accept runs that ended SucceededWithIssues. |
| `allowFailedBuilds` | — | boolean | `false` | `true`, `false` | No. Shown when `buildType` = `specific` and `buildVersionToDownload` != `specific` | Also accept runs that failed. |
| `artifactName` | `artifact` | string | — | — | No | Artifact to download. Empty downloads every artifact of the run, each into its own subfolder. |
| `itemPattern` | `patterns` | multiLine | `**` | minimatch patterns, one per line | No | Files to keep from the artifact. See step 5 for how lines combine. |
| `targetPath` | `path`, `downloadPath` | filePath | `$(Pipeline.Workspace)` | — | Yes | Root folder for the download. Absolute, or relative to `$(System.DefaultWorkingDirectory)`. |

## Outputs

| Output | Description |
|---|---|
| `BuildNumber` | Id of the run the artifacts came from. Despite the name it holds the run id, as at the source. Read it as `$(<stepName>.BuildNumber)`. |
| `runId` | *Extension.* Same value as `BuildNumber`. Read it as `$(<stepName>.runId)`. |

## Behaviour

1. Pick the source run:
   - `buildType: current`: this run. On a redeploy, the server has already rewritten this to
     the original run's id (see below).
   - A pipeline alias: the run that `resources.pipelines` resolved for this run.
   - `buildType: specific`: a run of `definition` in `project`:
     - `specificBuildWithTriggering: true` and this run was triggered by a run of
       `definition`: that run.
     - Otherwise by `buildVersionToDownload`. `latest` takes the newest successful run.
       `latestFromBranch` takes the newest successful run on `branchName`. `specific` takes the
       run `pipelineId`.
   - `tags` narrows the candidates. `allowPartiallySucceededBuilds: true` lets runs that ended
     SucceededWithIssues count. `allowFailedBuilds: true` lets failed runs count. Each flag
     works on its own.
2. For each artifact, the agent asks the server for a presigned GET URL. The job token limits
   the request to artifacts this dispatch may read.
3. The agent downloads the tar.gz and computes its sha256. A sha256 that differs from the
   value stored at publish time fails the task, and nothing is extracted.
4. The agent extracts the files into the target folder:
   - `targetPath` left at its default: an artifact of the current run, or of a specific run,
     lands in `$(Pipeline.Workspace)/<artifact>`. An artifact of a pipeline resource lands in
     `$(Pipeline.Workspace)/<alias>/<artifact>`.
   - `targetPath` set and `artifactName` set: the files land directly in `targetPath`.
   - `targetPath` set and `artifactName` empty: each artifact lands in
     `targetPath/<artifact>`.
5. A file is kept when it matches any line of `itemPattern`. A line that starts with `!` does
   not remove a file that another line already matched.
6. The task sets `BuildNumber` and `runId`.

The task fails when no run matches, the artifact does not exist, a download fails, or a sha256
does not match.

### Redeploy resolution

A redeploy re-runs only the deployment jobs of an older successful run. The server rewrites the
plan before any agent sees it:
- `ArtifactDownload@1` with `buildType: current` (or `source: current`) is rewritten to the
  original run's id.
- The automatic download in the `deploy` hook also takes the original run's artifacts.
- The sha256 check in step 3 proves that the agent installs exactly the bytes that the
  original run published.

The YAML cannot switch this rewrite off. See
[../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

### Automatic download in deployment jobs

The `deploy` hook of a deployment job downloads the run's artifacts with this task on its own.
Add `download: none` to the hook's steps to turn that off.

### Shorthand

The `download` shorthand compiles to this task. `download` sets `source` (the alias of
`buildType`), `artifact` sets `artifactName`, and `patterns` sets `itemPattern`. This step:

```yaml
- download: current
  artifact: drop
  patterns: '**/*.zip'
```

is the same as:

```yaml
- task: ArtifactDownload@1
  inputs:
    source: current
    artifact: drop
    patterns: '**/*.zip'
```

`download: <alias>` sets `source: <alias>`. `download: none` is not a task; it only turns off
the automatic download in a deployment job.

## Examples

Download from a pipeline resource, in a pipeline that the resource triggers:

```yaml
resources:
  pipelines:
    - pipeline: api
      source: orders-api
      trigger:
        branches: { include: [ main ] }

steps:
  - download: api
    artifact: migrations
  - bash: ls $(Pipeline.Workspace)/api/migrations
```

Take the newest main-branch run of another pipeline, and record which run it was:

```yaml
steps:
  - task: ArtifactDownload@1
    name: fetch
    inputs:
      source: specific
      project: platform
      pipeline: orders-api
      runVersion: latestFromBranch
      runBranch: refs/heads/main
      artifact: image-ref
      path: $(Pipeline.Workspace)/upstream
  - bash: echo "Using run $(fetch.runId)"
```

## Migrating

See [task-map](../migration/task-map.md).
