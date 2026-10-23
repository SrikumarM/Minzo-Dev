# ClusterManifestUpdate@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Updates parts of the application and service manifests in a packaged application for a cloud
cluster service. It does one of two updates per step: set manifest versions, or pin container
images to their digests. Add one step for each update you need.

The task edits files on the agent and calls no cloud service. It is in the Cloud tier because it
serves that cluster service's package format.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. The task needs Windows PowerShell. |
| Automatic demands | `Agent.OS -equals Windows` |
| Pool | Agent pools, in a build job. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `updateType` | — | pickList | `Manifest versions` | `Manifest versions`, `Docker image settings` | Yes | Which update this step makes. |
| `applicationPackagePath` | — | filePath | — | A path without a trailing `/` or `\`. Wildcards and macros allowed. | Yes | Folder of the packaged application. |
| `versionSuffix` | — | string | `.$(Build.BuildNumber)` | — | When `updateType` = `Manifest versions` | Value written into the versions. |
| `versionBehavior` | — | pickList | `Append` | `Append`, `Replace` | No. Shown when `updateType` = `Manifest versions` | Add `versionSuffix` to each existing version, or use it as the whole version. |
| `updateOnlyChanged` | — | boolean | `false` | `true`, `false` | No. Shown when `updateType` = `Manifest versions` | Give the new version only to packages that differ from an earlier build. The others keep the earlier build's version. |
| `pkgArtifactName` | — | string | — | An artifact name | No. Shown when `updateType` = `Manifest versions` and `updateOnlyChanged` = `true` | Artifact of the earlier build that holds the package to compare with. |
| `logAllChanges` | — | boolean | `true` | `true`, `false` | No. Shown when `updateType` = `Manifest versions` and `updateOnlyChanged` = `true` | Compare every file and log each one added, removed or changed. With `false`, a package's comparison stops at its first difference. |
| `compareType` | — | pickList | `LastSuccessful` | `LastSuccessful` (last successful build), `Specific` (a given build) | No. Shown when `updateType` = `Manifest versions` and `updateOnlyChanged` = `true` | Which earlier build to compare against. |
| `buildNumber` | — | string | — | A build number of this pipeline | No. Shown when `updateType` = `Manifest versions` and `compareType` = `Specific` | Earlier build to compare against. |
| `overwriteExistingPkgArtifact` | — | boolean | `true` | `true`, `false` | No. Shown when `updateType` = `Manifest versions` and `updateOnlyChanged` = `true` | Download the earlier artifact again even when a copy is already on the agent. |
| `imageNamesPath` | — | filePath | — | A text file, one image name per line | No. Shown when `updateType` = `Docker image settings` | Names of the images to pin, in the same order as the digests file. |
| `imageDigestsPath` | — | filePath | — | A text file, one `registry/image@digest` per line | When `updateType` = `Docker image settings` | Digests of the pushed images. |

## Outputs

None.

## Behaviour

1. `Manifest versions`: the same as
   [`ClusterAppVersionUpdate@1`](ClusterAppVersionUpdate.md#behaviour). With
   `overwriteExistingPkgArtifact: false`, a copy of `pkgArtifactName` already on the agent is
   reused.
2. `Docker image settings`:
   - The agent reads `imageDigestsPath`, and `imageNamesPath` when set. Line N of one file goes
     with line N of the other.
   - In each service manifest, it replaces the matching image reference with the
     `registry/image@digest` form.
   - Which images are updated when `imageNamesPath` is empty: TBD.
3. The task fails when a manifest cannot be parsed, or the two files have different line counts.

## Examples

Pin images to the digests written by an earlier push:

```yaml
steps:
  - task: ClusterManifestUpdate@1
    inputs:
      updateType: Docker image settings
      applicationPackagePath: $(Build.ArtifactStagingDirectory)/pkg/OrdersApp
      imageNamesPath: $(Build.ArtifactStagingDirectory)/image-names.txt
      imageDigestsPath: $(Build.ArtifactStagingDirectory)/image-digests.txt
```

Set versions, then pin images, in two steps:

```yaml
steps:
  - task: ClusterManifestUpdate@1
    inputs:
      applicationPackagePath: $(Build.ArtifactStagingDirectory)/pkg/OrdersApp
      versionBehavior: Replace
      versionSuffix: 1.4.$(Build.BuildId)
  - task: ClusterManifestUpdate@1
    inputs:
      updateType: Docker image settings
      applicationPackagePath: $(Build.ArtifactStagingDirectory)/pkg/OrdersApp
      imageDigestsPath: $(Build.ArtifactStagingDirectory)/image-digests.txt
```

## Migrating

See [task-map](../migration/task-map.md).
