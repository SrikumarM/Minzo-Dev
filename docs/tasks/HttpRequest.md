# HttpRequest@1

> Status: design specification. The task arrives with the Tier 1 task catalogue in milestone M12,
> on agents and in `pool: server`. Until then a server job that reaches it fails the step with
> `HttpRequest@1 runs in pool: server from milestone M12`.

> Tier: T1. Implemented in v1.

## Purpose

Sends an HTTP request and decides success from the response, or waits for the called service
to report back. It can retry until the check passes. It runs in a `pool: server` job, or on an
agent, where it can reach `localhost`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | The server, or Linux and Windows agents |
| Automatic demands | None. The task is built into the agent and the server. |
| Pool | `pool: server`, or agent pools (*extension*). |

Where to run it:
- **In `pool: server`.** The request leaves from the platform server, and no agent is used.
  Agent-local addresses are out of reach. This is the only place where
  `waitForCompletion: 'true'` works.
- **On an agent** (*extension*). The request leaves from the agent machine. Use this for health
  checks against `localhost` on a deployment target, or for endpoints that only that network
  can reach.

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectionType` | `connectedServiceNameSelector` | pickList | `connectedServiceName` | `connectedServiceName`, `connectedServiceNameCloud`, `connectedServiceNamePlatform` | Yes | Kind of connection that gives the base URL and the credentials: generic, a cloud provider's management API, or an instance of this platform. |
| `serviceConnection` | `connectedServiceName`, `genericService` | connection:generic | — | — | When `connectionType` = `connectedServiceName` and `url` is empty (*extension*: the `url` part) | Generic connection. Its URL is the base URL, and its auth is added to the request. |
| `cloudServiceConnection` | `connectedServiceNameCloud`, `cloudConnection` | connection:cloud | — | — | When `connectionType` = `connectedServiceNameCloud` | Cloud connection, for calls to the provider's management API. The provider's management endpoint is the base URL. |
| `platformServiceConnection` | `connectedServiceNamePlatform` | connection:generic | — | — | When `connectionType` = `connectedServiceNamePlatform` | Connection to an instance of this platform, for calls to its REST API. The connection URL is the base URL. |
| `method` | — | pickList | `POST` | `OPTIONS`, `GET`, `HEAD`, `POST`, `PUT`, `DELETE`, `TRACE`, `PATCH` | Yes | HTTP method. |
| `headers` | — | multiLine | See [Default headers](#default-headers) | — | No | Request headers, as a JSON object of names to values. |
| `body` | — | multiLine | — | — | No. Shown when `method` ≠ `GET` and `method` ≠ `HEAD` | Request body, usually JSON. |
| `urlSuffix` | — | string | — | — | No | Path and query string appended to the base URL, such as `/releases/42` or `?state=open`. |
| `waitForCompletion` | — | pickList | `false` | `true`, `false` | Yes | `false`: the response decides the result. `true`: the task waits until the called service posts a completion event back to the server. `true` needs `pool: server`. |
| `successCriteria` | — | string | — | — | No. Shown when `waitForCompletion` = `false` | Expression that must be true for success. `root` holds the response body parsed as JSON, for example `eq(root['status'], 'ok')`. |
| `url` | — | string | — | An absolute `http` or `https` URL | No | *Extension.* Full request URL. When set, no connection is needed and the base URL of any connection is ignored. |
| `expectedStatus` | — | string | — | — | No | *Extension.* Status code the response must have, for example `'200'`. Lists and ranges: TBD. |
| `retries` | — | int | `0` | `0` or more | No | *Extension.* Extra attempts after a failed check, a network error or a timeout. |
| `retryIntervalSeconds` | — | int | TBD | `0` or more | No | *Extension.* Seconds to wait between attempts. |
| `timeoutSeconds` | — | int | `20` | `1` or more | No | *Extension.* Time limit for each attempt, in seconds. |

### Default headers

When `headers` is not set, the task sends this object:

```json
{
  "Content-Type": "application/json",
  "PlanUrl": "$(System.ServerUri)",
  "ProjectId": "$(System.ProjectId)",
  "HubName": "$(System.HostType)",
  "PlanId": "$(System.PlanId)",
  "JobId": "$(System.JobId)",
  "TimelineId": "$(System.TimelineId)",
  "TaskInstanceId": "$(System.TaskInstanceId)"
}
```

**Security deviation from the source:** the default never contains the job token. When
`waitForCompletion` is `'true'`, the platform adds `"AuthToken"` holding a **single-use callback
token** that can only complete this one step and expires with it. Never put
`$(System.AccessToken)` in `headers` for an endpoint you do not run yourself.

## Outputs

| Output | Description |
|---|---|
| `statusCode` | *Extension.* HTTP status code of the last response. Read it as `$(<stepName>.statusCode)`. |

## Behaviour

1. Build the request:
   - URL: `url` when set. Otherwise the base URL of the connection that `connectionType`
     selects, followed by `urlSuffix`.
   - Credentials from that connection, unless `url` is set. Whether a connection's
     credentials also apply to `url`: TBD. The supported auth schemes: TBD.
   - `headers` and `body`, after `$(var)` macro expansion. `body` is not sent with `GET` or
     `HEAD`.
2. Send the request and wait up to `timeoutSeconds`.
3. With `waitForCompletion: 'false'`, check the response:
   - When `expectedStatus` is set, the status code must equal it.
   - When `successCriteria` is set, it must evaluate to true. In the expression, `root` holds
     the parsed JSON body and `statusCode` holds the status code. Value of `root` when the body
     is not JSON: TBD.
   - When both are set, both must pass. When neither is set, any `2xx` status passes.
4. With `waitForCompletion: 'true'` (server only), a `2xx` response starts the wait. The called
   service ends it by posting a completion event, with a result, to the server. The callback
   endpoint and its auth: TBD. The job's `timeoutInMinutes` limits the wait. On an agent, this
   value fails the task (TBD: or a compile error).
5. A failed check, a network error or a timeout counts as a failed attempt. The task waits
   `retryIntervalSeconds` and tries again, up to `retries` more times.
6. The task sets `statusCode` from the last response.
7. Result: Succeeded when an attempt passes the check, or when the callback reports success.
   Failed otherwise.

Secret values in headers, the URL or the body are masked in the log. Whether the response body
is written to the log: TBD.

The expression syntax is the one in [../expressions.md](../expressions.md).

## Examples

Health check on the deployment target after traffic is routed (agent):

```yaml
postRouteTraffic:
  steps:
    - task: HttpRequest@1
      displayName: Health check
      inputs:
        method: GET
        url: http://localhost:8080/health
        expectedStatus: '200'
        retries: 10
        retryIntervalSeconds: 6
```

Ask a change-management service from a server job, through a generic connection:

```yaml
jobs:
  - job: ChangeWindow
    pool: server
    steps:
      - task: HttpRequest@1
        name: cab
        inputs:
          connectionType: connectedServiceName
          serviceConnection: change-api
          method: GET
          urlSuffix: /changes/$(Build.BuildNumber)/status
          headers: |
            { "Accept": "application/json" }
          waitForCompletion: 'false'
          successCriteria: and(eq(statusCode, 200), eq(root['state'], 'approved'))
          retries: 30
          retryIntervalSeconds: 60
          timeoutSeconds: 20
```

## Migrating

See [task-map](../migration/task-map.md).
