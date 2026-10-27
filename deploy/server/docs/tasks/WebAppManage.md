# WebAppManage@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Runs one management operation on an app in a managed app-hosting service: swap slots, start, stop or restart the app, delete a slot, install site extensions, turn on availability monitoring, or start or stop its continuous background jobs.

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
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection for the app. |
| `Action` | — | `pickList` | `Swap Slots` | `Swap Slots`, `Start Web App`, `Stop Web App`, `Restart Web App`, `Start Swap With Preview`, `Complete Swap`, `Cancel Swap`, `Delete Slot`, `Install Extensions`, `Enable Continuous Monitoring`, `Start all continuous webjobs`, `Stop all continuous webjobs` | No | Operation to run on the app. |
| `WebAppName` | — | `string` | — | — | Yes | Name of an existing app. |
| `SpecifySlotOrASE` | `SpecifySlot` | `boolean` | `false` | — | No. Shown when `Action` != `Swap Slots` and `Action` != `Delete Slot` and `Action` != `Start Swap With Preview` and `Action` != `Complete Swap` and `Action` != `Cancel Swap` | Act on a slot or an isolated hosting environment (`ASE`) instead of production. |
| `ResourceGroupName` | — | `string` | — | — | Yes. Shown when `Action` = `Swap Slots` or `Action` = `Delete Slot` or `SpecifySlotOrASE` = `true` or `Action` = `Start Swap With Preview` or `Action` = `Complete Swap` or `Action` = `Cancel Swap` | Resource group of the app. |
| `SourceSlot` | — | `string` | — | — | Yes. Shown when `Action` = `Swap Slots` or `Action` = `Start Swap With Preview` or `Action` = `Complete Swap` | Slot whose content moves to the target slot in a swap. |
| `SwapWithProduction` | — | `boolean` | `true` | — | No. Shown when `Action` = `Swap Slots` or `Action` = `Start Swap With Preview` or `Action` = `Complete Swap` | Swap the source slot with production. Set to `false` to name `TargetSlot`. |
| `TargetSlot` | — | `string` | — | — | Yes. Shown when `SwapWithProduction` = `false` | Slot to swap with, when it is not production. |
| `PreserveVnet` | — | `boolean` | `false` | — | No. Shown when `Action` = `Swap Slots` or `Action` = `Start Swap With Preview` or `Action` = `Complete Swap` | Keep each slot's virtual network settings during the swap. |
| `Slot` | — | `string` | `production` | — | Yes. Shown when `Action` = `Delete Slot` or `Action` = `Cancel Swap` or `SpecifySlotOrASE` = `true` | Slot to act on. |
| `ExtensionsList` | — | `string` | — | — | Yes. Shown when `Action` = `Install Extensions` | Site extensions to install, as a comma-separated list of IDs. Restart the app afterwards. |
| `OutputVariable` | — | `string` | — | — | No. Shown when `Action` = `Install Extensions` | Deprecated. Variable that receives an installed extension's local path. Use the `LocalPathsForInstalledExtensions` output. |
| `MonitoringResourceGroupName` | — | `string` | — | — | Yes. Shown when `Action` = `Enable Continuous Monitoring` | Resource group of the monitoring resource. |
| `MonitoringResourceName` | — | `string` | — | — | Yes. Shown when `Action` = `Enable Continuous Monitoring` | Monitoring resource that records the availability data. |
| `MonitoringWebTestName` | — | `string` | — | — | No. Shown when `Action` = `Enable Continuous Monitoring` | Name of the availability web test to create or update. A default name is used when empty. |

## Outputs

| Output | Description |
|---|---|
| `LocalPathsForInstalledExtensions` | Comma-separated local install paths of the extensions, in the order of `ExtensionsList`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find the app, and the slot when one applies.
3. Run `Action`. A swap with preview takes three runs: `Start Swap With Preview`, then `Complete Swap` or `Cancel Swap`.
4. Wait until the operation finishes. A failure fails the task.
5. For `Install Extensions`, set `LocalPathsForInstalledExtensions`.

## Examples

Swap staging into production:

```yaml
steps:
  - task: WebAppManage@1
    inputs:
      cloudConnection: prod-cloud
      Action: Swap Slots
      WebAppName: contoso-web
      ResourceGroupName: rg-web-prod
      SourceSlot: staging
      SwapWithProduction: true
```

Restart a slot:

```yaml
steps:
  - task: WebAppManage@1
    inputs:
      cloudConnection: prod-cloud
      Action: Restart Web App
      WebAppName: contoso-web
      SpecifySlotOrASE: true
      ResourceGroupName: rg-web-prod
      Slot: staging
```

## Migrating

See [task-map](../migration/task-map.md).
