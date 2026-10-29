# ExternalJobQueue@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Queues a job on an external CI server and, by default, streams its console output and waits
for it to finish. The step passes or fails with the external job's result.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Outbound HTTP or HTTPS from the agent to the external CI server, and a `generic` connection to it. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `serverEndpoint` | — | connection:generic | — | A `generic` connection | Yes | Connection with the server's URL, and a user name with an API token or password, or a token alone. |
| `jobName` | — | string | — | — | Yes | Name of the job to queue. It must match the name on the server exactly. A job in a folder is `<folder>/<job>`. |
| `isMultibranchJob` | — | boolean | `false` | `true`, `false` | No | The job is a multibranch pipeline, so a branch must be given. |
| `multibranchPipelineBranch` | — | string | — | — | When `isMultibranchJob` = `true` | Branch of the multibranch pipeline to queue. |
| `captureConsole` | — | boolean | `true` | `true`, `false` | No | Stream the job's console output, wait for it to finish, and take its result. With `false`, the step ends as soon as the job leaves the server's queue. |
| `capturePipeline` | — | boolean | `true` | `true`, `false` | No. Shown when `captureConsole` = `true`. | Wait for the whole downstream pipeline the job starts, not only the first job. |
| `isParameterizedJob` | `parameterizedJob` | boolean | `false` | `true`, `false` | No | The job takes parameters. Set it even when every parameter keeps its default. |
| `jobParameters` | — | multiLine | — | — | No. Shown when `isParameterizedJob` = `true`. | Parameters, one `name=value` per line. `name=` sets an empty value. Boolean, choice, password and string parameters are supported. |
| `failOnUnstableResult` | — | boolean | `false` | `true`, `false` | No | Treat an unstable result as a failure. With `false`, unstable passes with a warning. |
| `retryCount` | — | string | `3` | A whole number, 0 or more | No | Retries of a read (GET) when the connection to the server fails. The queue request is not retried. |
| `delayBetweenRetries` | — | string | `60` | A whole number of seconds | No | Seconds between connection retries. |

## Outputs

| Output | Description |
|---|---|
| `EXTERNAL_JOB_ID` | Build number of the job instance this step queued. `ExternalJobArtifactDownload@1` can use it as `ciBuildNumber` to fetch that instance's artifacts. Read it as `$(<stepName>.EXTERNAL_JOB_ID)`; a step without a `name` sets no output. |

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent calls the server's REST API under the connection's URL. A user name goes with the
   connection's password, or its token, as Basic auth, which is how the server's API tokens
   are sent; a connection with a token and no user name sends it as a bearer token. The
   masker hides the password, the token and the Basic auth value in the log.
3. It asks `/crumbIssuer/api/json` for a CSRF crumb and sends it, in the header the server
   names, with the queue request, in the same session. A server that answers 404 there has
   CSRF protection off, and the task queues without a crumb.
4. The job's URL path is `/job/<segment>` for each `/`-separated part of `jobName`, each part
   URL-escaped, so `team/orders-integration` is the job `orders-integration` in the folder
   `team`. A multibranch job adds `/job/<branch item>`, where the branch item is the branch
   name with `%` and `/` escaped once, as the server names it (`%25` and `%2F`), and then
   URL-escaped: `release/1.2` becomes `/job/release%252F1.2`.
5. It queues the job with `POST <job>/build`, or `POST <job>/buildWithParameters` when
   `isParameterizedJob: true`, with each line of `jobParameters` as a form field: the name is
   the text before the first `=`, without surrounding spaces, and the value everything after
   it. A non-empty line without `=` fails the task. A job the server does not have, or the
   connection cannot see (404), fails the task.
6. The server answers with the URL of a queue item. The task polls `<queue item>/api/json`
   every 5 seconds, logs why the job waits, and stops when the item names a build number. It
   sets `EXTERNAL_JOB_ID` to that number. A queue item cancelled on the server fails the task.
   The task reads the queue item and the build under the connection's URL, whatever host name
   the server reports for itself.
7. With `captureConsole: false`, the step succeeds once the job has left the queue and has a
   build number; the task does not wait for the build to end.
8. Otherwise it reads `<build>/logText/progressiveText?start=<n>` every 5 seconds and writes
   each line of console output to the log, through the secret masker, in a folded group. The
   server's `X-Text-Size` header gives the next start, and `X-More-Data: true` says more is
   coming. Once the output is complete, the task reads the build's result.
9. With `capturePipeline: true`, after a build that ends `SUCCESS` or `UNSTABLE`, the task
   reads the job's downstream projects and, for each, the build that this build started (the
   build whose upstream cause names it). It waits for that build while it is in the server's
   queue, and for up to 2 minutes for it to appear. A downstream job that does not appear in
   that time is logged and not followed: it was not triggered, for example because of the
   upstream result. Each followed build is streamed and judged like the first, and its own
   downstream jobs are followed in turn ([TD-198](../tech-debt.md#register)).
10. The step's result is the worst of the followed builds: `SUCCESS` passes; `UNSTABLE` fails
    when `failOnUnstableResult: true`, and otherwise passes with a warning (Succeeded with
    issues); any other result, such as `FAILURE`, `ABORTED` or `NOT_BUILT`, fails the task and
    names the build.
11. For a read (GET), a network error or a 5xx answer is tried again `retryCount` times,
    `delayBetweenRetries` seconds apart. The queue request (`POST`) is never tried again: it
    may have reached the server and queued the job, so a second one could queue it twice. A
    network error or a 5xx answer to it fails the task. The credentials refused (401 or 403)
    fail the task at once and name the connection.
12. The step has no timeout of its own: the job's and step's timeouts apply. A cancelled step
    stops polling at once; the job on the external CI server keeps running.

Deviations from the reference task:

- `serverEndpoint` takes a `generic` connection, not a connection kind of its own: no new
  connection kind was added for the external CI server. Its URL is the server's URL; a user
  name with an API token as the password, or a token alone, are its credentials.
- With `captureConsole: false`, the task waits until the job leaves the queue, so that
  `EXTERNAL_JOB_ID` is set.
- A downstream job is found through the server's downstream projects and the upstream cause of
  its build only; jobs a pipeline script starts are not followed.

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
