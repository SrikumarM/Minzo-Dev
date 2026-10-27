# PolicyComplianceGate@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Checks whether cloud resources comply with the governance policies assigned to them. It runs without an agent, as a step in a server job or as an environment check.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Any. The task runs in the server, not on an agent. |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | None. No agent is used. |
| Pool | `pool: server` only (agentless). |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection that can read policy compliance. |
| `ResourceGroupName` | — | `string` | — | — | No | Resource group to check. |
| `Resources` | — | `string` | — | — | No | Names of the resources to check, in that group. |
| `RetryDuration` | — | `string` | `00:02:00` | — | No | How long to keep polling a compliance scan before the result counts, as `hh:mm:ss`. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Start an on-demand compliance scan for the group or the resources.
3. Poll the scan until it ends or `RetryDuration` passes.
4. Succeed when no checked resource is non-compliant. Otherwise fail and list the non-compliant resources and policies.

## Examples

Gate a deployment on policy compliance in a server job:

```yaml
jobs:
  - job: PolicyCheck
    pool: server
    steps:
      - task: PolicyComplianceGate@1
        inputs:
          cloudConnection: prod-cloud
          ResourceGroupName: rg-web-prod
          RetryDuration: '00:05:00'
```

## Migrating

See [task-map](../migration/task-map.md).
