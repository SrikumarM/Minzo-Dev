# DownloadArtifact@1

> Status: design specification (Phase A). Not implemented yet.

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

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `source` | string | TBD | `current`, `specific`, or a `resources.pipelines` alias | TBD | Where the artifacts come from. |
| `pipeline` | string | — | — | When `source: specific` | The other pipeline. Whether it takes a name, an id or both: TBD. |
| `runVersion` | pickList | TBD | `latest`, `latestFromBranch`, `specific` | TBD | Which run of `pipeline` to use. |
| `runBranch` | string | — | — | When `runVersion: latestFromBranch` | Branch to take the latest run from, for example `refs/heads/main`. |
| `runId` | string | — | — | When `runVersion: specific` | Id of the run to download from. |
| `tags` | string | TBD | — | No | Use only runs that carry these tags. List format: TBD. |
| `allowPartiallySucceeded` | boolean | TBD | `true`, `false` | No | Also accept runs that ended SucceededWithIssues. |
| `artifact` | string | TBD | — | TBD | Artifact name. Behaviour when it is empty (for example, download all): TBD. |
| `patterns` | multiLine | `**` | minimatch patterns, one per line | No | Files to keep from the artifact. |
| `path` | filePath | `$(Pipeline.Workspace)` | — | No | Root folder for the download. |

## Outputs

| Output | Description |
|---|---|
| `runId` | Id of the run the artifacts came from. Read it as `$(<stepName>.runId)`. |

## Behaviour

1. Pick the source run:
   - `source: current`: this run. On a redeploy, the server has already rewritten this to the
     original run's id (see below).
   - A pipeline alias: the run that `resources.pipelines` resolved for this run.
   - `source: specific`: a run of `pipeline` chosen by `runVersion`:
     - `latest`: the newest successful run.
     - `latestFromBranch`: the newest successful run on `runBranch`.
     - `specific`: the run `runId`.
   - `tags` narrows the candidates. `allowPartiallySucceeded: true` lets runs that ended
     SucceededWithIssues count.
2. For each artifact, the agent asks the server for a presigned GET URL. The job token limits
   the request to artifacts this dispatch may read.
3. The agent downloads the tar.gz and computes its sha256. A sha256 that differs from the
   value stored at publish time fails the task, and nothing is extracted.
4. The agent extracts the files that match `patterns`:
   - With the default `path`, an artifact of the current run lands in
     `$(Pipeline.Workspace)/<artifact>`.
   - An artifact of a pipeline resource lands in `$(Pipeline.Workspace)/<alias>/<artifact>`.
   - The layout under an explicit `path`: TBD.
5. The task sets the `runId` output.

The task fails when no run matches, the artifact does not exist, a download fails, or a sha256
does not match.

### Redeploy resolution

A redeploy re-runs only the deployment jobs of an older successful run. The server rewrites the
plan before any agent sees it:
- `DownloadArtifact@1` with `source: current` is rewritten to the original run's id.
- The automatic download in the `deploy` hook also takes the original run's artifacts.
- The sha256 check in step 3 proves that the agent installs exactly the bytes that the
  original run published.

The YAML cannot switch this rewrite off. See
[../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

### Automatic download in deployment jobs

The `deploy` hook of a deployment job downloads the run's artifacts with this task on its own.
Add `download: none` to the hook's steps to turn that off.

## Examples

Download one artifact of the current run:

```yaml
steps:
  - download: current
    artifact: drop
    patterns: '**/*.zip'
  - powershell: Get-ChildItem $(Pipeline.Workspace)/drop
```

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

Take the newest main-branch build of another pipeline, and record which run it was:

```yaml
steps:
  - task: DownloadArtifact@1
    name: fetch
    inputs:
      source: specific
      pipeline: orders-api
      runVersion: latestFromBranch
      runBranch: refs/heads/main
      artifact: image-ref
      path: $(Pipeline.Workspace)/upstream
  - bash: echo "Using run $(fetch.runId)"
```

## Shorthand

The `download` shorthand compiles to this task. This step:

```yaml
- download: current
  artifact: drop
  patterns: '**/*.zip'
```

is the same as:

```yaml
- task: DownloadArtifact@1
  inputs:
    source: current
    artifact: drop
    patterns: '**/*.zip'
```

`download: <alias>` sets `source: <alias>`. `download: none` is not a task; it only turns off
the automatic download in a deployment job.

## Migrating

See [docs/migration/README.md](../migration/README.md).
