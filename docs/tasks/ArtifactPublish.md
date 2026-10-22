# ArtifactPublish@1

> Status: implemented in milestone M9 (`publishLocation: pipeline`). `filepath` stays a compile error.
>
> Tier: T1. Ships in v1.

## Purpose

Uploads a file or folder from the agent to the platform's object storage as a named artifact of
the current run. Once published, an artifact cannot be changed or replaced. It is the task
behind the `publish` shorthand.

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
| `targetPath` | `path` | filePath | `$(Pipeline.Workspace)` | An existing file or folder. No wildcards. | Yes | What to publish. An absolute path, or a path relative to the default working directory. Macros are expanded. |
| `artifact` | `artifactName` | string | — | See [Artifact names](#artifact-names). Unique within the run, without regard to case. | No | Name of the artifact, for example `drop`. When it is empty, the agent names it `<job>_<dispatchId>_<step seq>`, which is unique within the run. |
| `publishLocation` | `artifactType` | pickList | `pipeline` | `pipeline`, `filepath` | Yes | Where the artifact goes. `pipeline`: the platform's object storage. `filepath`: a file share. Not supported in v1 (compile error). |
| `fileSharePath` | — | string | — | — | When `publishLocation` = `filepath` | Share folder that would receive a copy of the files. Not supported in v1 (compile error), because `filepath` is not. |
| `parallel` | — | boolean | `false` | `true`, `false` | No. Shown when `publishLocation` = `filepath` | Copy to the share with several threads. Not supported in v1 (compile error), because `filepath` is not. |
| `parallelCount` | — | string | `8` | `1` to `128` | No. Shown when `publishLocation` = `filepath` and `parallel` = `true` | Number of copy threads. Not supported in v1 (compile error), because `filepath` is not. |
| `properties` | — | multiLine | — | A JSON object of at most 16 KiB. Every key starts with `user-`. | No | Custom metadata, stored with the artifact's record. |

## Outputs

None.

## Behaviour

1. The compiler rejects `publishLocation: filepath`, and any of `fileSharePath`, `parallel` or
   `parallelCount`, with a compile error.
2. When `artifact` is empty, the agent names it `<job>_<dispatchId>_<step seq>`.
3. The agent packs `targetPath` into a tar.gz file under `$(Agent.TempDirectory)` and computes
   its sha256 as it writes. A presigned upload needs the size first, so the archive is staged
   on disk. A single file is packed as a one-entry archive. The archive keeps regular files,
   folders and relative links that stay inside `targetPath`, with permission bits only (no
   owners, no setuid). A link whose target is absolute or leaves `targetPath` fails the task,
   naming the link. An archive over 5 GB fails the task.
4. The agent asks the server for a presigned PUT URL for this dispatch, the artifact name and
   the archive's size. The URL is valid for 15 minutes and for that size only.
5. The agent uploads the file to
   `<bucket>/<project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz`. A network error or a
   `5xx` answer is retried with a fresh URL, up to 5 attempts.
6. The agent commits the upload with the sha256 and the size. The server reads the object's
   size from storage, checks it against the reported size, and stores the sha256.
7. The server records the artifact in an insert-only table. The database rejects any update
   or delete of that row.
8. The temporary file is deleted, whatever the outcome, also when the step is canceled.

A step retry (`retryCountOnTaskFailure`) whose name this job already committed, with the same
sha256, succeeds without uploading again and logs "already published by this job". A second
publish of the name with other bytes fails, also in the same job.

Immutability rules:
- An artifact name can be published once per run. A second publish with the same name in the
  same run fails.
- A published artifact is never overwritten. A redeploy of an older run downloads exactly the
  bytes that run published, checked against the stored sha256.
- Artifacts of runs that serve as redeploy sources, and of the newest `CI_ARTIFACT_KEEP_RUNS`
  (default 10) successful runs of each pipeline, are never pruned. Other artifacts are pruned
  `CI_ARTIFACT_RETENTION_DAYS` (default 30) days after their run finished
  ([../configuration.md](../configuration.md)).
- Turn on bucket versioning and object lock as a second line of defence. See
  [../security.md](../security.md).

The task fails when:
- `targetPath` does not exist.
- The name has a character that is not allowed, or is already used in this run.
- `properties` is not a JSON object, or a key does not start with `user-`.
- The upload fails, or the upload expired before commit.
- The size check at commit fails.
- The job already started 100 uploads, or the run already holds 1,000 artifacts.

### Artifact names

An artifact name becomes a folder on Linux and Windows agents. It must:
- not be empty, and be at most 255 bytes of UTF-8;
- not be `.` or `..`, and not start or end with a dot or a space;
- hold none of `\`, `/`, `"`, `:`, `<`, `>`, `|`, `*`, `?` and no control character;
- not be a name Windows reserves for a device, such as `CON`, `NUL`, `COM1` or `LPT9`, with or
  without an extension.

In a matrix or a deployment to several targets, every copy of the job runs the same step: give
each copy its own name, for example `drop-$(System.JobName)`, or only the first publish
succeeds.

See [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md) for the full model.

## Examples

Publish a package folder with the shorthand:

```yaml
steps:
  - publish: $(Build.ArtifactStagingDirectory)/pkg
    artifact: drop
    displayName: Publish artifact (immutable)
```

Publish a single image reference file for later deployment stages, with metadata:

```yaml
steps:
  - bash: echo "registry.internal/acme/orders-api:$(Build.BuildNumber)" > $(Build.ArtifactStagingDirectory)/image.txt
  - task: ArtifactPublish@1
    displayName: Publish image reference
    inputs:
      path: $(Build.ArtifactStagingDirectory)/image.txt
      artifactName: image-ref
      properties: |
        { "user-commit": "$(Build.SourceVersion)", "user-kind": "image-ref" }
```

## Shorthand

The `publish` shorthand compiles to this task. This step:

```yaml
- publish: $(Build.ArtifactStagingDirectory)/pkg
  artifact: drop
```

is the same as:

```yaml
- task: ArtifactPublish@1
  inputs:
    targetPath: $(Build.ArtifactStagingDirectory)/pkg
    artifact: drop
```

## Migrating

See [task-map](../migration/task-map.md).
