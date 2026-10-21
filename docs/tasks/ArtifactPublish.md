# ArtifactPublish@1

> Status: design specification (Phase A). Not implemented yet.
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
| `artifact` | `artifactName` | string | — | Any name without `\`, `/`, `"`, `:`, `<`, `>`, `\|`, `*` or `?`. Unique within the run. | No | Name of the artifact, for example `drop`. When it is empty, the platform picks a name that is unique within the job. Format of that name: TBD. |
| `publishLocation` | `artifactType` | pickList | `pipeline` | `pipeline`, `filepath` | Yes | Where the artifact goes. `pipeline`: the platform's object storage. `filepath`: a file share. Not supported in v1 (compile error). |
| `fileSharePath` | — | string | — | — | When `publishLocation` = `filepath` | Share folder that would receive a copy of the files. Not supported in v1 (compile error), because `filepath` is not. |
| `parallel` | — | boolean | `false` | `true`, `false` | No. Shown when `publishLocation` = `filepath` | Copy to the share with several threads. Not supported in v1 (compile error), because `filepath` is not. |
| `parallelCount` | — | string | `8` | `1` to `128` | No. Shown when `publishLocation` = `filepath` and `parallel` = `true` | Number of copy threads. Not supported in v1 (compile error), because `filepath` is not. |
| `properties` | — | multiLine | — | A JSON object. Every key starts with `user-`. | No | Custom metadata kept with the artifact. Where the server stores it: TBD. |

## Outputs

None.

## Behaviour

1. The compiler rejects `publishLocation: filepath`, and any of `fileSharePath`, `parallel` or
   `parallelCount`, with a compile error.
2. When `artifact` is empty, the agent picks a name unique within the job.
3. The agent packs `targetPath` into a tar.gz stream and computes its sha256 as it writes.
   Nothing is staged on disk first. A single file is packed as a one-entry archive.
4. The agent asks the server for a presigned PUT URL for this dispatch and artifact name.
5. The agent uploads the stream to
   `<bucket>/<project>/<pipeline>/<runId>/<artifact>.tar.gz`.
6. The agent commits the upload with the sha256 and the size. The server reads the object's
   size from storage, checks it against the reported size, and stores the sha256.
7. The server records the artifact in an insert-only table. The database rejects any update
   or delete of that row.

Immutability rules:
- An artifact name can be published once per run. A second publish with the same name in the
  same run fails.
- A published artifact is never overwritten. A redeploy of an older run downloads exactly the
  bytes that run published, checked against the stored sha256.
- Artifacts of runs that serve as redeploy sources, and of the last N successful runs, are never
  pruned. Other artifacts are pruned after a retention period. N and the period are server
  settings (values TBD).
- Turn on bucket versioning and object lock as a second line of defence. See
  [../security.md](../security.md).

The task fails when:
- `targetPath` does not exist.
- The name has a character that is not allowed, or is already used in this run.
- `properties` is not a JSON object, or a key does not start with `user-`.
- The upload fails.
- The size check at commit fails.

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
