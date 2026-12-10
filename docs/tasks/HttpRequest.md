# HttpRequest@1

> Status: implemented in milestone M12, on agents and in `pool: server`.
> `waitForCompletion: 'true'` is a compile error ([TD-69](../tech-debt.md#register)). In
> `pool: server`, the `statusCode` output does not reach later jobs, and a secret variable in the
> inputs fails the step ([TD-72](../tech-debt.md#register)).

> Tier: T1. Implemented in v1.

## Purpose

Sends an HTTP request and decides success from the response. It can retry until the check
passes. It runs in a `pool: server` job, or on an agent, where it can reach `localhost`.
Waiting for the called service to report back is not supported in v1.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | The server, or Linux and Windows agents |
| Automatic demands | None. The task is built into the agent and the server. |
| Pool | `pool: server`, or agent pools (*extension*). |

Where to run it:
- **In `pool: server`.** The request leaves from the platform server's leader, and no agent is
  used. Agent-local addresses are out of reach. The base URL comes only from a generic
  connection that an administrator registered, so a pipeline cannot point the server at an
  address of its choosing: `url` is a compile error there.
- **On an agent** (*extension*). The request leaves from the agent machine. Use this for health
  checks against `localhost` on a deployment target, or for endpoints that only that network
  can reach. The base URL comes from a generic connection or from `url`, never both.

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectionType` | `connectedServiceNameSelector` | pickList | `connectedServiceName` | `connectedServiceName`, `connectedServiceNameCloud`, `connectedServiceNamePlatform` | Yes | Kind of connection that gives the base URL and the credentials: generic, a cloud provider's management API, or an instance of this platform. |
| `serviceConnection` | `connectedServiceName`, `genericService` | connection:generic | — | — | When `connectionType` = `connectedServiceName` and `url` is empty (*extension*: the `url` part) | Generic connection. Its URL is the base URL, and its auth is added to the request: a token as a Bearer token, else the username and password as Basic auth, and its headers, if any. Setting it together with `url` is a compile error. |
| `cloudServiceConnection` | `connectedServiceNameCloud`, `cloudConnection` | connection:cloud | — | — | When `connectionType` = `connectedServiceNameCloud` | Cloud connection, for calls to the provider's management API. The provider's management endpoint is the base URL. Not supported until cloud provider adapters exist: setting it is a compile error. |
| `platformServiceConnection` | `connectedServiceNamePlatform` | connection:generic | — | — | When `connectionType` = `connectedServiceNamePlatform` | Connection to an instance of this platform, for calls to its REST API. The connection URL is the base URL. |
| `method` | — | pickList | `POST` | `OPTIONS`, `GET`, `HEAD`, `POST`, `PUT`, `DELETE`, `TRACE`, `PATCH` | Yes | HTTP method. |
| `headers` | — | multiLine | See [Default headers](#default-headers) | — | No | Request headers, as a JSON object of names to values. |
| `body` | — | multiLine | — | — | No. Shown when `method` ≠ `GET` and `method` ≠ `HEAD` | Request body, usually JSON. |
| `urlSuffix` | — | string | — | — | No | Path and query string appended to the base URL, such as `/releases/42` or `?state=open`. |
| `waitForCompletion` | — | pickList | `false` | `true` (not supported in v1, compile error), `false` | Yes | `false`: the response decides the result. `true` would wait until the called service posts a completion event back to the server; v1 has no callback route ([TD-69](../tech-debt.md#register)). |
| `successCriteria` | — | string | — | — | No. Shown when `waitForCompletion` = `false` | Expression that must be true for success. `root` holds the response body parsed as JSON, or the body text when it is not JSON, for example `eq(root['status'], 'ok')`. An expression that does not parse is a compile error. |
| `url` | — | string | — | An absolute `http` or `https` URL | No | *Extension.* Full request URL, for agent jobs. Setting it together with `serviceConnection`, or in a `pool: server` job, is a compile error. A connection's credentials never go to `url`. |
| `expectedStatus` | — | string | — | Status codes and `NNN-NNN` ranges, comma-separated | No | *Extension.* Status codes the response must have, for example `'200'` or `'200,204-206'`. Empty means any `2xx`. |
| `retries` | — | int | `0` | `0` or more | No | *Extension.* Extra attempts after a failed check, a network error or a timeout. |
| `retryIntervalSeconds` | — | int | `10` | `0` or more | No | *Extension.* Seconds to wait between attempts. |
| `timeoutSeconds` | — | int | `20` | `1` or more | No | *Extension.* Time limit for each attempt, in seconds. In `pool: server`, at most 300. |

### Default headers

When `headers` is not set or empty, the task sends this object, with its macros expanded:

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

**Security deviation from the source:** the default never contains the job token. Never put
`$(System.AccessToken)` in `headers` for an endpoint you do not run yourself.

## Outputs

| Output | Description |
|---|---|
| `statusCode` | *Extension.* HTTP status code of the last response, on an agent. Read it as `$(<stepName>.statusCode)`. In `pool: server` the status goes into the step's record message instead, and no later job can read it ([TD-72](../tech-debt.md#register)). |

## Behaviour

1. At compile time, reject `waitForCompletion: 'true'`, any cloud connection input, a
   `successCriteria` that does not parse, `url` together with `serviceConnection`, and `url`
   in a `pool: server` job.
2. Build the request:
   - URL: `url` when set. Otherwise the base URL of the generic connection that
     `connectionType` selects, followed by `urlSuffix`. A request built from a connection must
     keep the connection URL's scheme, host and port after `urlSuffix` is joined. A suffix
     such as `@169.254.169.254/` that changes the host fails the step before anything is sent,
     naming both hosts.
   - Credentials from that connection: a token is sent as a Bearer token, else the username
     and password as Basic auth. A request to `url` carries no connection credentials.
   - *Extension.* The connection's headers, if any, each replacing a `headers` entry of the same
     name. Their values are masked like the token.
   - `headers`, a JSON object of names to text values, and `body`, after `$(var)` macro
     expansion. `body` is not sent with `GET` or `HEAD`.
3. Send the request and wait up to `timeoutSeconds`. In `pool: server` the wait is also at most
   300 seconds and no longer than the job has left. Redirects are not followed: a `3xx` answer is the response. At most 1 MiB of
   the response body is read.
4. Check the response:
   - The status code must be in `expectedStatus`, or be a `2xx` when it is empty.
   - When `successCriteria` is set, it must then evaluate to true. In the expression, `root`
     holds the parsed JSON body, or the body text when the body is not JSON, and `statusCode`
     holds the status code.
5. A failed check, a network error or a timeout counts as a failed attempt. The task waits
   `retryIntervalSeconds` and tries again, up to `retries` more times.
6. On an agent, the task sets `statusCode` from each response and logs the status and up to
   the first 4 KiB of the body through the secret masker. In `pool: server`, the status and
   that excerpt, masked with the connection's secrets, go into the step's record message.
7. Result: Succeeded when an attempt passes the check. Failed otherwise, with the reason of
   the last attempt.

Secret values in headers, the URL or the body are masked in the log.

### In `pool: server`

- The request leaves from a pool of 16 workers on the scheduler's leader, never from inside a
  scheduler transaction. The scheduler reads the stored result on a later pass.
- An attempt waits at most 300 seconds, whatever `timeoutSeconds` says, so a slow endpoint
  cannot hold a worker for the whole job. A longer `timeoutSeconds` still counts as 300.
- When all 16 workers are busy and their queue is full, the request waits. It is sent again,
  as the same attempt, on the step's next reconcile after a worker frees up.
- Delivery is at least once. When an attempt has no result 30 seconds after its wait limit
  (`timeoutSeconds`, at most 300 seconds) has passed, for example because the leader changed,
  the server sends it again. Call only endpoints that can take a repeated request.
- A cancel or a timeout of the job wins over a result that arrives later.
- A run of a pull request from a fork receives no connections, so its step fails naming the
  connection.
- A secret variable in any input fails the step, naming the variable: a server request takes
  its credentials only from its generic connection ([TD-72](../tech-debt.md#register)).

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
