# MonitorAlertsConfigure@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.
>
> Kept for completeness only. This task is not planned. Use `CloudCli@1` instead.

## Purpose

Creates or updates metric alert rules on one cloud resource, and sets who is emailed when an alert fires.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | TBD. Set by the provider adapter (for example a cloud CLI or SDK on the agent). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection for the resource. |
| `ResourceGroupName` | — | `string` | — | — | Yes | Resource group of the resource. |
| `ResourceType` | — | `pickList` | `Provider.Insights/components` | `Provider.Insights/components`, `Provider.Web/sites`, `Provider.Storage/storageAccounts`, `Provider.Compute/virtualMachines` | Yes | Type of the resource. |
| `ResourceName` | — | `string` | — | — | Yes | Name of the resource. |
| `AlertRules` | — | `multiLine` | — | — | Yes | Alert rules to set on the resource, as a JSON list. |
| `NotifyServiceOwners` | — | `boolean` | — | — | No | Email everyone who has owner, contributor or reader access to the resource group. |
| `NotifyEmails` | — | `string` | — | — | No | More email addresses, separated by semicolons. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find `ResourceName` of `ResourceType` in `ResourceGroupName`.
3. Create or update each rule in `AlertRules` on it, with the email recipients.

## Examples

Set one alert rule (prefer a `CloudCli@1` script):

```yaml
steps:
  - task: MonitorAlertsConfigure@1
    inputs:
      cloudConnection: prod-cloud
      ResourceGroupName: rg-web-prod
      ResourceType: Provider.Web/sites
      ResourceName: contoso-web
      AlertRules: '[{"alertName":"HighCpu","metric":"CpuTime","thresholdCondition":"GreaterThan","thresholdValue":"80","timePeriod":"PT5M"}]'
      NotifyEmails: ops@example.com
```

## Migrating

See [task-map](../migration/task-map.md).
