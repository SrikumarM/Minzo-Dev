# InvokeREST@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Sends an HTTP request and decides success from the status code and, optionally, an expression
over the response. It retries until the check passes or the attempts run out. It runs on an
agent, where it can reach `localhost`, or in a `pool: server` job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents, or the server |
| Automatic demands | None. The task is built into the agent and the server. |
| Pool | Agent pools, or `pool: server`. |

Where to run it:
- **On an agent.** The request leaves from the agent machine. Use this for health checks
  against `localhost` on a deployment target, or for endpoints only that network can reach.
- **In `pool: server`.** The request leaves from the platform server, and no agent is used.
  Agent-local addresses are out of reach.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `connection` | connection:generic | TBD | A generic service connection | When `urlSuffix` is used | Gives the base URL and the credentials. |
| `method` | pickList | `POST` | `OPTIONS`, `GET`, `HEAD`, `POST`, `PUT`, `DELETE`, `TRACE`, `PATCH` | No | HTTP method. |
| `url` | string | — | An absolute `http` or `https` URL | When no `connection` is set | Full request URL. Whether `url` may be combined with `connection`: TBD. |
| `urlSuffix` | string | TBD | — | No | Path and query appended to the connection's base URL. |
| `headers` | multiLine | TBD | A JSON object of header names to values | No | Request headers. |
| `body` | multiLine | TBD | — | No | Request body. Handling for `GET` and `HEAD`: TBD. |
| `expectedStatus` | string | TBD | — | No | Status code the response must have, for example `'200'`. Whether lists or ranges are allowed: TBD. |
| `successCriteria` | string | TBD | An expression | No | Must be true for success. It can use `root` (the response body parsed as JSON) and `statusCode`. |
| `retries` | int | TBD | `0` or more | No | Extra attempts after a failed check. |
| `retryIntervalSeconds` | int | TBD | `0` or more | No | Wait between attempts, in seconds. |
| `timeoutSeconds` | int | TBD | — | No | Time limit for a request. Whether it applies per attempt or to the whole task: TBD. |

## Outputs

| Output | Description |
|---|---|
| `statusCode` | HTTP status code of the last response. Read it as `$(<stepName>.statusCode)`. |

## Behaviour

1. Build the request:
   - URL: `url`, or the connection's base URL followed by `urlSuffix`.
   - Credentials from `connection`, when set. The supported auth schemes: TBD.
   - `headers` and `body`, after `$(var)` macro expansion.
2. Send the request and wait up to `timeoutSeconds`.
3. Check the response:
   - When `expectedStatus` is set, the status code must equal it.
   - When `successCriteria` is set, it must evaluate to true. In the expression, `root` holds
     the parsed JSON body and `statusCode` holds the status code. Value of `root` when the body
     is not JSON: TBD.
   - When both are set, both must pass. When neither is set: TBD.
4. A failed check, a network error or a timeout counts as a failed attempt. The task waits
   `retryIntervalSeconds` and tries again, up to `retries` more times.
5. The task sets `statusCode` from the last response.
6. Result: Succeeded when an attempt passes the check. Failed when every attempt fails.

Secret values in headers, the URL or the body are masked in the log. Whether the response body
is written to the log: TBD.

The expression syntax is the one in [../expressions.md](../expressions.md).

## Examples

Health check on the deployment target after traffic is routed:

```yaml
postRouteTraffic:
  steps:
    - task: InvokeREST@1
      displayName: Health check
      inputs:
        method: GET
        url: http://localhost:8080/health
        expectedStatus: '200'
        retries: 10
        retryIntervalSeconds: 6
```

Ask a change-management service from a server job, through a connection:

```yaml
jobs:
  - job: ChangeWindow
    pool: server
    steps:
      - task: InvokeREST@1
        name: cab
        inputs:
          connection: change-api
          method: GET
          urlSuffix: /changes/$(Build.BuildNumber)/status
          successCriteria: and(eq(statusCode, 200), eq(root['state'], 'approved'))
          retries: 30
          retryIntervalSeconds: 60
          timeoutSeconds: 20
```

Post a JSON body with headers:

```yaml
steps:
  - task: InvokeREST@1
    inputs:
      connection: release-notes-api
      method: POST
      urlSuffix: /releases
      headers: |
        { "Content-Type": "application/json", "X-Source": "ci" }
      body: |
        { "app": "orders-api", "version": "$(Build.BuildNumber)", "commit": "$(Build.SourceVersion)" }
      expectedStatus: '201'
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
