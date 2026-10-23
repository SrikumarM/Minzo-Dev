# ExternalJobQueue@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Queues a job on an external CI server and, by default, streams its console output and waits
for it to finish. The step passes or fails with the external job's result.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Outbound HTTPS from the agent to the external CI server. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `serverEndpoint` | — | connection:external-ci | — | — | Yes | External CI connection with the server's URL and credentials. |
| `jobName` | — | string | — | — | Yes | Name of the job to queue. It must match the name on the server exactly. |
| `isMultibranchJob` | — | boolean | `false` | `true`, `false` | No | The job is a multibranch pipeline, so a branch must be given. |
| `multibranchPipelineBranch` | — | string | — | — | When `isMultibranchJob` = `true` | Branch of the multibranch pipeline to queue. |
| `captureConsole` | — | boolean | `true` | `true`, `false` | No | Stream the job's console output, wait for it to finish, and take its result. With `false`, the step ends as soon as the job is queued. |
| `capturePipeline` | — | boolean | `true` | `true`, `false` | No. Shown when `captureConsole` = `true`. | Wait for the whole downstream pipeline the job starts, not only the first job. |
| `isParameterizedJob` | `parameterizedJob` | boolean | `false` | `true`, `false` | No | The job takes parameters. Set it even when every parameter keeps its default. |
| `jobParameters` | — | multiLine | — | — | No. Shown when `isParameterizedJob` = `true`. | Parameters, one `name=value` per line. `name=` sets an empty value. Boolean, choice, password and string parameters are supported. |
| `failOnUnstableResult` | — | boolean | `false` | `true`, `false` | No | Treat an unstable result as a failure. With `false`, unstable counts as success. |
| `retryCount` | — | string | `3` | — | No | Retries when the connection to the server fails. |
| `delayBetweenRetries` | — | string | `60` | — | No | Seconds between connection retries. |

## Outputs

| Output | Description |
|---|---|
| `EXTERNAL_JOB_ID` | ID of the job instance this step queued. `ExternalJobArtifactDownload@1` can use it to fetch that instance's artifacts. Read it as `$(<stepName>.EXTERNAL_JOB_ID)`. |

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task queues `jobName`, on `multibranchPipelineBranch` for a multibranch job, with
   `jobParameters` when `isParameterizedJob: true`. It sets `EXTERNAL_JOB_ID`.
3. A connection error is retried `retryCount` times, `delayBetweenRetries` seconds apart.
4. With `captureConsole: false`, the step succeeds once the job is queued.
5. Otherwise it streams the console output, through the secret masker, until the job ends.
   With `capturePipeline: true`, it follows the downstream jobs too.
6. The task fails when the job fails or is aborted, when the result is unstable and
   `failOnUnstableResult: true`, or when the server is still unreachable after the retries.

## Examples

Queue a parameterized job and wait for it:

```yaml
steps:
  - task: ExternalJobQueue@1
    name: legacy
    inputs:
      serverEndpoint: legacy-ci
      jobName: orders-integration
      isParameterizedJob: true
      jobParameters: |
        commitId=$(Build.SourceVersion)
        environment=staging
      failOnUnstableResult: true
  - bash: echo "Queued external job $(legacy.EXTERNAL_JOB_ID)"
```

## Migrating

See [task-map](../migration/task-map.md).
