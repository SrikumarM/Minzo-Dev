# MonitorAlertGate@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Queries the monitoring alerts of a cloud resource group from a server job. The step passes when
no alert matches the filters, and fails when at least one does. Use it to hold back a deployment
while the target shows active alerts.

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
| `connectedServiceNameCloud` | — | connection:cloud | — | A `cloud` connection | Yes | Connection whose identity may read the alerts. |
| `ResourceGroupName` | — | string | — | — | Yes | Resource group whose alerts are queried. |
| `filterType` | — | pickList | `none` | `resource`, `alertrule`, `none` | Yes | Narrow the query to one resource, to one alert rule, or not at all. |
| `resource` | — | string | — | — | When `filterType` = `resource` | Resource whose alerts count. |
| `alertRule` | — | string | — | — | When `filterType` = `alertrule` | Alert rule whose alerts count. |
| `severity` | — | pickList, several values | `Sev0,Sev1,Sev2,Sev3,Sev4` | One or more of `Sev0`, `Sev1`, `Sev2`, `Sev3`, `Sev4`, comma-separated | No | Severities that count. |
| `timeRange` | — | pickList | `1h` | `1h` (past hour), `1d` (past 24 hours), `7d` (past 7 days), `30d` (past 30 days) | No | How far back to look. |
| `alertState` | — | pickList, several values | `Acknowledged,New` | One or more of `New`, `Acknowledged`, `Closed`, comma-separated | No | Alert states that count. |
| `monitorCondition` | — | pickList | `Fired` | `Fired ` (with a trailing space, as at the source), `Resolved` | No | Whether alerts whose condition fired, or alerts whose condition resolved, count. |

The source lists the `Fired` value with a trailing space, while the default has none. Whether the
platform trims the value: TBD.

## Outputs

None.

## Behaviour

1. The scheduler runs the task in the server when it reaches the `pool: server` job.
2. The provider adapter of `connectedServiceNameCloud` queries the alerts of
   `ResourceGroupName` in `timeRange`. It narrows them to `resource` or `alertRule` as
   `filterType` says.
3. It keeps the alerts that match `severity`, `alertState` and `monitorCondition`.
4. The task succeeds when no alert is left. It fails when at least one is, and logs each one.
5. The task samples once. Whether it can poll until the alerts clear, and whether it can serve
   as an environment check: TBD. See
   [../environments-and-approvals.md](../environments-and-approvals.md).

## Examples

Stop the release while a severe alert is active:

```yaml
jobs:
  - job: AlertGate
    pool: server
    steps:
      - task: MonitorAlertGate@1
        inputs:
          connectedServiceNameCloud: prod-cloud
          ResourceGroupName: orders-prod
          severity: Sev0,Sev1
```

Check one alert rule over the past day:

```yaml
jobs:
  - job: AlertGate
    pool: server
    steps:
      - task: MonitorAlertGate@1
        inputs:
          connectedServiceNameCloud: prod-cloud
          ResourceGroupName: orders-prod
          filterType: alertrule
          alertRule: orders-api-5xx-rate
          timeRange: 1d
          alertState: New
```

## Migrating

See [task-map](../migration/task-map.md).
