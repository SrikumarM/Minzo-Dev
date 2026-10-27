# ExternalJobArtifactDownload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: T3. Backlog, no date set.

## Purpose

Downloads the artifacts that a job on an external CI server produced, into a folder on the
agent. It reads them from the external CI server itself, or from cloud object storage when the
external job copied its artifacts there. It can also save the commits that the external builds
contain.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Network | Outbound HTTPS to the external CI server, or to the object storage for propagated artifacts. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `ciServerConnection` | `serverEndpoint` | connection:external-ci | — | An `external-ci` connection | Yes | Connection to the external CI server: its URL and credentials. |
| `jobName` | — | string | — | — | Yes | Exact name of the job on the external CI server. |
| `ciJobType` | — | string | — | — | No. Shown when `jobName` = `invalidjobName`, so never in practice | Kind of the external job. The task detects it. |
| `saveTo` | — | filePath | `ciArtifacts` | — | Yes | Folder that receives the files. The task creates it when it is missing. |
| `ciBuild` | — | pickList | `LastSuccessfulBuild` | `LastSuccessfulBuild`, `BuildNumber` | Yes | Which external build to take the artifacts from: the last successful one, or the one in `ciBuildNumber`. |
| `ciBuildNumber` | — | string | `1` | A build number of the external job | When `ciBuild` = `BuildNumber` | External build to download from. |
| `itemPattern` | — | multiLine | `**` | minimatch patterns, one per line | No | Files to download. `**` takes every file of every artifact. `drop/**` takes the files of the `drop` artifact. |
| `downloadCommitsAndWorkItems` | — | boolean | `false` | `true`, `false` | No | Also save the commits and work-item links of the external builds as JSON files. Work items need a work-item tracker, which the platform does not have: TBD. |
| `startCiBuildNumber` | — | string | — | A build number of the external job | No. Shown when `downloadCommitsAndWorkItems` = `true` and `ciBuild` = `BuildNumber` | First external build of the range whose commits are saved. The range ends at `ciBuildNumber`. |
| `artifactDetailsFileNameSuffix` | — | string | — | — | No. Shown when `downloadCommitsAndWorkItems` = `invalid`, so never in practice | Suffix for the saved files: `commits_<suffix>.json` and `workitem_<suffix>.json`. Without it they are `commits.json` and `workitems.json`. |
| `propagatedArtifacts` | — | boolean | `false` | `true`, `false` | No | The external job copied its artifacts to cloud object storage. Read them there instead of from the external CI server. |
| `artifactProvider` | — | pickList | `objectStorage` | `objectStorage` | When `propagatedArtifacts` = `notValid`, so never in practice | Storage that holds propagated artifacts. |
| `ConnectedServiceNameCloud` | — | connection:cloud | — | A `cloud` connection | When `propagatedArtifacts` = `true` | Connection whose identity may read the storage. Its provider adapter is backlog. |
| `storageAccountName` | — | string | — | — | When `propagatedArtifacts` = `true` | Storage account that holds the artifacts. |
| `containerName` | — | string | — | — | When `propagatedArtifacts` = `true` | Container or bucket inside the account. |
| `commonVirtualPath` | — | string | — | — | No. Shown when `propagatedArtifacts` = `true` | Path prefix of the artifacts inside the container. |

## Outputs

None.

## Behaviour

1. The agent resolves the external build: the last successful build of `jobName`, or build
   `ciBuildNumber`.
2. It lists that build's artifacts:
   - From the external CI server's API, with the credentials of `ciServerConnection`.
   - With `propagatedArtifacts: true`, from `containerName` under `commonVirtualPath` in
     `storageAccountName`, through `ConnectedServiceNameCloud` and its provider adapter.
3. It downloads each file that matches `itemPattern` into `saveTo`, keeping the relative paths.
4. With `downloadCommitsAndWorkItems: true`, it writes the commits of the build, or of the
   builds from `startCiBuildNumber` to `ciBuildNumber`, to `commits.json` in `saveTo`. With
   `artifactDetailsFileNameSuffix`, the name is `commits_<suffix>.json`.
5. The task fails when the job or build is not found, the credentials are refused, or a file
   download fails. Whether no matching file is an error: TBD.

## Examples

Take the artifacts of the last successful external build:

```yaml
steps:
  - task: ExternalJobArtifactDownload@1
    inputs:
      ciServerConnection: legacy-ci
      jobName: orders-api-package
      saveTo: $(Pipeline.Workspace)/external
      itemPattern: |
        drop/**
        !drop/**/*.pdb
```

Take a given build and save its commits:

```yaml
steps:
  - task: ExternalJobArtifactDownload@1
    inputs:
      serverEndpoint: legacy-ci
      jobName: orders-api-package
      ciBuild: BuildNumber
      ciBuildNumber: '412'
      downloadCommitsAndWorkItems: true
      startCiBuildNumber: '405'
```

## Migrating

See [task-map](../migration/task-map.md).
