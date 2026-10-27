# FunctionInvoke@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Calls an HTTP-triggered function on a cloud function service from a server job, and decides the
step's result from the reply or from a callback. Use it as a pre- or post-deployment hook that
hands work to a function. To call a plain HTTP endpoint, use [`HttpRequest@1`](HttpRequest.md).

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Automatic demands | None. |
| Pool | `pool: server` only. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `cloudServiceConnection`, `connectedServiceCloud` | connection:cloud | — | A `cloud` connection | No | Connection whose identity gets an access token for the call. The provider adapter decides the token type. |
| `function` | — | string | — | An absolute `https` URL | Yes | Address of the function to call. |
| `key` | — | string | — | — | No | Function or host key that authorises the call. Keep it in a secret variable. The provider adapter decides how the key is sent. |
| `method` | — | pickList | `POST` | `OPTIONS`, `GET`, `HEAD`, `POST`, `PUT`, `DELETE`, `TRACE`, `PATCH` | Yes | HTTP method of the call. |
| `headers` | — | multiLine | See [Default headers](#default-headers) | A JSON object of header names to values | No | Headers sent with the call. |
| `queryParameters` | — | string | — | A query string without a leading `?` or `&` | No | Appended to the `function` URL. |
| `body` | — | multiLine | — | JSON | No. Shown when `method` is not `GET` and not `HEAD` | Request body. |
| `waitForCompletion` | — | pickList | `false` | `true` (callback), `false` (API response) | Yes | How the task learns the result. `false`: from the reply to the call. `true`: the function reports back later through the server's task-completion endpoint. |
| `successCriteria` | — | string | — | An expression | No. Shown when `waitForCompletion` = `false` | Extra condition on the reply. It can use `root`, the reply body parsed as JSON. For example `eq(root['status'], 'successful')`. |

### Default headers

When `headers` is not set, the task sends this object. The macros carry the run's coordinates,
so that a function that reports back can find the step:

```json
{
"Content-Type":"application/json",
"PlanUrl": "$(system.ServerUri)",
"ProjectId": "$(system.ProjectId)",
"HubName": "$(system.HostType)",
"PlanId": "$(system.PlanId)",
"JobId": "$(system.JobId)",
"TimelineId": "$(system.TimelineId)",
"TaskInstanceId": "$(system.TaskInstanceId)"
}
```

**Security deviation from the source:** the default never contains the job token. When
`waitForCompletion` is `'true'`, the platform adds `"AuthToken"` holding a **single-use callback
token** that can only complete this one step and expires with it. Never put
`$(System.AccessToken)` in `headers` for an endpoint you do not run yourself.

## Outputs

None.

## Behaviour

1. The scheduler runs the task in the server when it reaches the `pool: server` job.
2. When `cloudConnection` is set, the provider adapter gets an access token for the call.
3. The server builds the URL from `function` and `queryParameters`, adds `key` the way the
   adapter decides, expands macros in `headers` and `body`, and sends the call.
4. `waitForCompletion: false`:
   - The call must return a success status. Which statuses count: TBD.
   - When `successCriteria` is set, it must also be true. The reply body does not affect the
     result otherwise.
5. `waitForCompletion: true`:
   - The server waits for the function to report the result through the task-completion
     endpoint. The endpoint and its payload: TBD.
   - The job's `timeoutInMinutes` limits the wait.
6. Canceling the run ends the wait, and the task is canceled.

The expression syntax is the one in [../expressions.md](../expressions.md).

## Examples

Ask a function whether the release may go ahead:

```yaml
jobs:
  - job: ReleaseCheck
    pool: server
    steps:
      - task: FunctionInvoke@1
        inputs:
          function: https://functions.example.internal/api/release-check
          key: $(releaseCheckKey)
          method: POST
          headers: |
            { "Content-Type": "application/json" }
          body: |
            { "app": "orders-api", "version": "$(Build.BuildNumber)" }
          waitForCompletion: 'false'
          successCriteria: eq(root['status'], 'successful')
```

Hand a long job to a function that reports back:

```yaml
jobs:
  - job: Migrate
    pool: server
    timeoutInMinutes: 60
    steps:
      - task: FunctionInvoke@1
        inputs:
          cloudConnection: prod-cloud
          function: https://functions.example.internal/api/run-migration
          waitForCompletion: 'true'
```

## Migrating

See [task-map](../migration/task-map.md).
