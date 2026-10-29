# ExternalJobArtifactDownload@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Downloads the artifacts that a job on an external CI server produced, into a folder on the
agent. It reads them from the external CI server itself. It can also save the commits that the
external builds contain. Reading artifacts that the external job copied to cloud object storage
is not built yet: it needs a cloud connection.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Network | Outbound HTTP or HTTPS to the external CI server. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `ciServerConnection` | `serverEndpoint` | connection:generic | — | A `generic` connection | Yes | Connection to the external CI server: its URL, and a user name with an API token or password, or a token alone. |
| `jobName` | — | string | — | — | Yes | Exact name of the job on the external CI server. A job in a folder, or a branch of a multibranch job, is `<folder>/<job>`. Write a `/` inside a branch name as `%2F`, as the server names the branch: `orders/release%2F1.2`. |
| `ciJobType` | — | string | — | — | No. Shown when `jobName` = `invalidjobName`, so never in practice | Kind of the external job. Accepted and ignored: the folder path in `jobName` covers every kind. |
| `saveTo` | — | filePath | `ciArtifacts` | — | Yes | Folder that receives the files. The task creates it when it is missing. |
| `ciBuild` | — | pickList | `LastSuccessfulBuild` | `LastSuccessfulBuild`, `BuildNumber` | Yes | Which external build to take the artifacts from: the last successful one, or the one in `ciBuildNumber`. |
| `ciBuildNumber` | — | string | `1` | A build number of the external job | When `ciBuild` = `BuildNumber` | External build to download from. `ExternalJobQueue@1`'s `EXTERNAL_JOB_ID` output is one. |
| `itemPattern` | — | multiLine | `**` | Patterns, one per line | No | Files to download, matched against each artifact's path in the build. `**` takes every file. `drop/**` takes the files under `drop`. |
| `downloadCommitsAndWorkItems` | — | boolean | `false` | `true`, `false` | No | Also save the commits of the external builds as a JSON file. Work items are not saved: the platform has no work-item tracker. |
| `startCiBuildNumber` | — | string | — | A build number of the external job | No. Shown when `downloadCommitsAndWorkItems` = `true` and `ciBuild` = `BuildNumber` | First external build of the range whose commits are saved. The range ends at `ciBuildNumber`. |
| `artifactDetailsFileNameSuffix` | — | string | — | — | No. Shown when `downloadCommitsAndWorkItems` = `invalid`, so never in practice | Suffix for the saved file: `commits_<suffix>.json`. Without it the file is `commits.json`. |
| `propagatedArtifacts` | — | boolean | `false` | `false` | No | `true` would read the artifacts from cloud object storage; it fails to compile, because cloud connections are not built yet. |
| `artifactProvider` | — | pickList | `objectStorage` | `objectStorage` | When `propagatedArtifacts` = `notValid`, so never in practice | Storage that holds propagated artifacts. Setting it fails to compile. |
| `ConnectedServiceNameCloud` | — | connection:cloud | — | A `cloud` connection | When `propagatedArtifacts` = `true` | Connection whose identity may read the storage. Setting it fails to compile: cloud connections are not built yet. |
| `storageAccountName` | — | string | — | — | When `propagatedArtifacts` = `true` | Storage account that holds the artifacts. Setting it fails to compile. |
| `containerName` | — | string | — | — | When `propagatedArtifacts` = `true` | Container or bucket inside the account. Setting it fails to compile. |
| `commonVirtualPath` | — | string | — | — | No. Shown when `propagatedArtifacts` = `true` | Path prefix of the artifacts inside the container. Setting it fails to compile. |

## Outputs

None.

## Behaviour

1. The agent calls the external CI server's REST API under the connection's URL, with the
   connection's credentials as `ExternalJobQueue@1` sends them: a user name with the password
   or token as Basic auth, or a token alone as a bearer token. The masker hides them in the
   log. The job's URL path is `/job/<segment>` for each `/`-separated part of `jobName`, each
   part URL-escaped, so the branch `orders/release%2F1.2` is `/job/orders/job/release%252F1.2`.
2. It reads the build, `<job>/lastSuccessfulBuild/api/json` or `<job>/<ciBuildNumber>/api/json`,
   with its number and its artifacts' paths, and logs the build number.
3. It keeps each artifact whose path `itemPattern` matches. The lines work as in
   `ArtifactDownload@1`: `**` for any folders, `*` and `?` within a name, and a line that
   starts with `!` keeps every path its pattern does not match. An artifact is kept when any
   line keeps it, so `!**/*.pdb` alone takes every file but the symbols.
4. It downloads each kept artifact from `<job>/<number>/artifact/<path>` into `saveTo`,
   keeping the relative path, through a temporary file renamed when it is complete, and logs
   it with its size. An existing file of the same name is replaced. A kept artifact whose path
   is absolute, holds a `\`, an empty, `.` or `..` segment, or would leave `saveTo` fails the
   task before anything is downloaded; `saveTo` is opened so that a link inside it cannot lead
   a file outside either.
5. No kept artifact: the step succeeds with a warning, and still saves the commits when asked.
6. With `downloadCommitsAndWorkItems: true`, it writes the commits of the build, or, with
   `ciBuild: BuildNumber` and `startCiBuildNumber`, of the builds from `startCiBuildNumber` to
   `ciBuildNumber`, newest build first, to `commits.json` in `saveTo`. With
   `artifactDetailsFileNameSuffix`, the name is `commits_<suffix>.json`. The file is a JSON
   array of objects with `id`, `message`, `author`, `timestamp` (RFC 3339, UTC, when the server
   gives one) and `build`; it is `[]` when the builds have no commits. A build of the range
   that the server no longer has is skipped and logged. A `startCiBuildNumber` after
   `ciBuildNumber` fails the task. Work items are not saved, and no `workitems.json` is
   written: the platform has no work-item tracker. The log says so.
7. The task fails when the job or build is not found or the connection cannot see it (404),
   the credentials are refused (401 or 403, naming the connection), or a file download fails.
   A failed request is not tried again ([TD-199](../tech-debt.md#register)).
8. `propagatedArtifacts: true` and the storage inputs fail to compile: cloud connections are
   not built yet ([TD-179](../tech-debt.md#register)).

Deviations from the reference task:

- `ciServerConnection` takes a `generic` connection, not a connection kind of its own: no new
  connection kind was added for the external CI server.
- Artifacts are downloaded one file at a time from the server, not from cloud storage, and
  `ciJobType` is not used: a multibranch branch or a folder job is the `/`-separated path in
  `jobName`.
- Work items are not saved; only commits are.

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
