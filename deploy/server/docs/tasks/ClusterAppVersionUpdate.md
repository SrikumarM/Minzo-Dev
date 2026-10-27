# ClusterAppVersionUpdate@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Updates the application and service versions in the manifest files of a packaged application for
a cloud cluster service. It can append a value to each version or replace it, and it can update
only the packages that changed since an earlier build.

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
| `applicationPackagePath` | — | filePath | — | A path. Wildcards and macros allowed. | Yes | Folder of the packaged application. |
| `versionSuffix` | — | string | `.$(Build.BuildNumber)` | — | Yes | Value written into the versions. |
| `versionBehavior` | — | pickList | `Append` | `Append`, `Replace` | No | Add `versionSuffix` to each existing version, or use it as the whole version. |
| `updateOnlyChanged` | — | boolean | `false` | `true`, `false` | No | Change the version only of packages that differ from an earlier build. Use deterministic compiler settings, or every package looks changed. |
| `pkgArtifactName` | — | string | — | An artifact name | No. Shown when `updateOnlyChanged` = `true` | Artifact of the earlier build that holds its application package. |
| `logAllChanges` | — | boolean | `true` | `true`, `false` | No. Shown when `updateOnlyChanged` = `true` | Compare every file and log each one added, removed or changed. With `false`, a package's comparison stops at its first difference. |
| `compareType` | — | pickList | `LastSuccessful` | `LastSuccessful` (last successful build), `Specific` (a given build) | No. Shown when `updateOnlyChanged` = `true` | Which earlier build to compare against. |
| `buildNumber` | — | string | — | A build number of this pipeline | No. Shown when `compareType` = `Specific` | Earlier build to compare against. |

## Outputs

None.

## Behaviour

1. The agent finds the application manifest and the service manifests under
   `applicationPackagePath`.
2. Without `updateOnlyChanged`, it sets every application and service version: `versionSuffix`
   is appended for `Append`, or becomes the version for `Replace`.
3. With `updateOnlyChanged: true`:
   - It downloads `pkgArtifactName` from the last successful run, or from run `buildNumber`,
     through the store that [`ArtifactDownload@1`](ArtifactDownload.md) reads.
   - It compares each package with the earlier one, logging each difference when
     `logAllChanges: true`.
   - A changed package gets the new version. An unchanged one keeps the earlier build's version.
4. The task fails when no manifest is found or a manifest cannot be parsed.

## Examples

Append the build number to every version:

```yaml
steps:
  - task: ClusterAppVersionUpdate@1
    inputs:
      applicationPackagePath: $(Build.ArtifactStagingDirectory)/pkg/OrdersApp
```

Update only the packages that changed since the last successful build:

```yaml
steps:
  - task: ClusterAppVersionUpdate@1
    inputs:
      applicationPackagePath: $(Build.ArtifactStagingDirectory)/pkg/OrdersApp
      versionSuffix: .$(Build.BuildNumber)
      updateOnlyChanged: true
      pkgArtifactName: drop
```

## Migrating

See [task-map](../migration/task-map.md).
