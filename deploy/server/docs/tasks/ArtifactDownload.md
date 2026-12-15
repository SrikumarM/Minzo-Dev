# ArtifactDownload@1

> Status: implemented in milestone M9. `tags` matches no run: runs carry no tags yet.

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
   - `buildType: current`: this run. A rerun of a stage reads the same run's artifacts. Only in a
     redeploy run, made before redeploy was removed, does it mean the original run (see below).
   - A pipeline alias: the run that `resources.pipelines` resolved for this run.
   - `buildType: specific`: a run of `definition` in `project`:
     - `specificBuildWithTriggering: true` and this run was triggered by a run of
       `definition`: that run.
     - Otherwise by `buildVersionToDownload`. `latest` takes the newest successful run.
       `latestFromBranch` takes the newest successful run on `branchName`. `specific` takes the
       run `pipelineId`.
   - `tags` narrows the candidates. Runs carry no tags yet, so a `tags` filter fails the task
     with "run tags are not supported". `allowPartiallySucceededBuilds: true` lets runs that
     ended SucceededWithIssues count. `allowFailedBuilds: true` lets failed runs count. Each
     flag works on its own.
   - A rule (`latest`, `latestFromBranch`) never picks a pull request run or a redeploy run.
     `pipelineId` may name any run of the project.
   - The run must be in this run's project: downloads from another project's runs are not
     supported. A pull request run from a fork reads only its own artifacts, and no other run
     reads a fork run's artifacts.
2. For each artifact, the agent asks the server for a presigned GET URL. The job token limits
   the request to artifacts this dispatch may read. A pruned artifact cannot be downloaded.
3. The agent downloads the artifact (a tar.gz, or the single file itself) to
   `$(Agent.TempDirectory)` and computes its sha256. A
   sha256 that differs from the value stored at publish time fails the task, and nothing of
   that artifact is extracted. A network error or a `5xx` answer is retried with a fresh URL,
   up to 5 attempts.
4. Before it writes any file, the agent checks every entry of the archive: only files, folders
   and links; no name that leaves the target folder (`..`, an absolute path, `\` or `:`); no
   link whose target leaves it; at most 64 GiB and 1,000,000 entries. Any failure fails the
   task with nothing of that artifact extracted. A Windows agent fails an archive that holds a
   link, naming it.
   An artifact that was published as a single file is not an archive: the agent checks its
   sha256, then writes the file under its own name, for example `dev-build.zip`, into the folder
   the rules below name, with no extraction. A file already there is replaced. `itemPattern` is
   tested against the file name.
5. The agent extracts the files into the target folder, with permission bits only:
   - `targetPath` left at its default: an artifact of the current run, or of a specific run,
     lands in `$(Pipeline.Workspace)/<artifact>`. An artifact of a pipeline resource lands in
     `$(Pipeline.Workspace)/<alias>/<artifact>`. That folder is emptied first, so it holds
     exactly the artifact's files. An artifact whose folder would be `s`, `a`, `b`,
     `TestResults` or a pipeline resource alias, in any case, fails the task.
   - `targetPath` set and `artifactName` set: the files land directly in `targetPath`. Files
     already there stay.
   - `targetPath` set and `artifactName` empty: each artifact lands in
     `targetPath/<artifact>`. Files already there stay.
   No write follows a link out of the target folder.
6. A file is kept when it matches any line of `itemPattern`. A line that starts with `!` keeps
   every file its pattern does not match; it does not remove a file that another line already
   matched. A pattern that keeps no file gives a warning, not a failure.
7. The task sets `BuildNumber` and `runId`.

The task fails when no run matches, the artifact does not exist, a download fails, or a sha256
does not match. With `artifactName` empty, a run without artifacts fails the task, except in the
automatic download of a `deploy` hook, which then succeeds with nothing downloaded.

### Redeploy resolution

Redeploy was removed on 2026-12-09: rerun the deploy stage instead. This section applies only to
redeploy runs made before that date. Such a run ran only the deployment jobs of an older successful
run, and the server decides which run its downloads read:
- `ArtifactDownload@1` with `buildType: current` (or `source: current`) takes the original
  run's artifacts.
- The automatic download in the `deploy` hook also takes the original run's artifacts.
- A pipeline resource keeps the run the original run pinned.
- A download that picks its run by rule (`latest`, `latestFromBranch`, or
  `specificBuildWithTriggering` without a pinned run) fails with "a redeploy deploys only pinned
  bytes".
- The sha256 check in step 3 proves that the agent installs exactly the bytes that the
  original run published.

The YAML cannot switch this rewrite off. See
[../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

### Automatic download in deployment jobs

The `deploy` hook of a deployment job downloads the run's artifacts with this task on its own,
as its first step, "Download artifacts". Add `download: none` to the hook's steps to turn that
off.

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
