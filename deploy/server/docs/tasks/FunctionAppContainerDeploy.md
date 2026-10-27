# FunctionAppContainerDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Points a container-based function app on a managed function service at a new image, and updates its settings.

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
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection for the deployment. |
| `appName` | — | `string` | — | — | Yes | Name of an existing container function app. |
| `deployToSlotOrASE` | — | `boolean` | `false` | — | No | Deploy to an existing slot, or to an isolated hosting environment (`ASE`). Both need the resource group. |
| `resourceGroupName` | — | `string` | — | — | Yes. Shown when `deployToSlotOrASE` = `true` | Resource group of the app. Needed for a slot or an isolated environment. |
| `slotName` | — | `string` | `production` | — | Yes. Shown when `deployToSlotOrASE` = `true` | Slot to deploy to. |
| `imageName` | — | `string` | — | — | Yes | Full image name: `<registry or namespace>/<repository>:<tag>`. |
| `containerCommand` | — | `string` | — | — | No | Startup command that runs after the deployment. |
| `appSettings` | — | `multiLine` | — | — | No | App settings to set, as `-key value` pairs. Quote values that contain spaces. |
| `configurationStrings` | — | `multiLine` | — | — | No | Site configuration settings to set, as `-key value` pairs. |

## Outputs

| Output | Description |
|---|---|
| `WebAppApplicationUrl` | URL of the app that was deployed. Read it as `$(<stepName>.WebAppApplicationUrl)`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find the app, and the slot when `deployToSlotOrASE` is `true`.
3. Set the app's image to `imageName`, and set `containerCommand`, `appSettings` and `configurationStrings`.
4. Set `WebAppApplicationUrl`.

## Examples

Deploy a function image:

```yaml
steps:
  - task: FunctionAppContainerDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appName: contoso-func-container
      imageName: registry.example.com/contoso/func:$(Build.BuildId)
```

## Migrating

See [task-map](../migration/task-map.md).
