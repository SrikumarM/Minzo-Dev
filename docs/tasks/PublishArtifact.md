# PublishArtifact@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Uploads a folder from the agent to object storage as a named artifact of the current run. Once
published, an artifact cannot be changed or replaced. It is the task behind the `publish`
shorthand.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Credentials | None on the agent. The server hands out a presigned URL for each upload. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `targetPath` | filePath | `$(Pipeline.Workspace)` | — | No | Folder to publish. Alias: `path`. Whether a single file is accepted: TBD. |
| `artifact` | string | TBD | Unique within the run | TBD | Artifact name. Alias: `artifactName`. |
| `properties` | multiLine | TBD | A JSON object | No | Extra metadata stored with the artifact. What the platform does with it: TBD. |

## Outputs

None.

## Behaviour

1. The agent packs `targetPath` into a tar.gz stream and computes its sha256 as it writes.
   Nothing is staged on disk first.
2. The agent asks the server for a presigned PUT URL for this dispatch and artifact name.
3. The agent uploads the stream to
   `<bucket>/<project>/<pipeline>/<runId>/<artifact>.tar.gz`.
4. The agent commits the upload with the sha256 and the size. The server reads the object's
   size from storage, checks it against the reported size, and stores the sha256.
5. The server records the artifact in an insert-only table. The database rejects any update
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
- The name is already used in this run.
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

Publish an image reference file for later deployment stages:

```yaml
steps:
  - bash: echo "registry.internal/acme/orders-api:$(Build.BuildNumber)" > $(Build.ArtifactStagingDirectory)/image.txt
  - task: PublishArtifact@1
    displayName: Publish image reference
    inputs:
      targetPath: $(Build.ArtifactStagingDirectory)
      artifact: image-ref
```

Publish with metadata:

```yaml
steps:
  - task: PublishArtifact@1
    inputs:
      path: $(Build.ArtifactStagingDirectory)/reports
      artifactName: reports
      properties: |
        { "commit": "$(Build.SourceVersion)", "kind": "test-reports" }
```

## Shorthand

The `publish` shorthand compiles to this task. This step:

```yaml
- publish: $(Build.ArtifactStagingDirectory)/pkg
  artifact: drop
```

is the same as:

```yaml
- task: PublishArtifact@1
  inputs:
    targetPath: $(Build.ArtifactStagingDirectory)/pkg
    artifact: drop
```

## Migrating

See [docs/migration/README.md](../migration/README.md).
