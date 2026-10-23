# FunctionAppDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys a package or folder to a function app on a managed function service, on Windows or Linux, and updates its settings.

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
| `appType` | — | `pickList` | — | `functionApp`, `functionAppLinux` | Yes | Windows or Linux function app. |
| `isFlexConsumption` | — | `boolean` | `false` | — | No | Set when the app runs on the flex consumption (serverless, per-instance scaling) plan. |
| `appName` | — | `string` | — | — | Yes | Name of an existing function app. |
| `deployToSlotOrASE` | — | `boolean` | `false` | — | No. Shown when `appType` is not empty and `isFlexConsumption` = `false` | Deploy to an existing slot, or to an isolated hosting environment (`ASE`). Both need the resource group. |
| `resourceGroupName` | — | `string` | — | — | Yes. Shown when `deployToSlotOrASE` = `true` | Resource group of the app. Needed for a slot or an isolated environment. |
| `slotName` | — | `string` | `production` | — | Yes. Shown when `deployToSlotOrASE` = `true` | Slot to deploy to. |
| `package` | — | `filePath` | `$(System.DefaultWorkingDirectory)/**/*.zip` | — | Yes | Package or folder to deploy: a zip, or a folder of build output. |
| `runtimeStack` | — | `pickList` | — | `DOTNET\|6.0`, `DOTNET-ISOLATED\|6.0`, `DOTNET-ISOLATED\|7.0`, `DOTNET-ISOLATED\|8.0`, `DOTNET-ISOLATED\|9.0`, `DOTNET-ISOLATED\|10.0`, `JAVA\|8`, `JAVA\|11`, `JAVA\|17`, `JAVA\|21`, `JAVA\|25`, `NODE\|14`, `NODE\|16`, `NODE\|18`, `NODE\|20`, `NODE\|22`, `NODE\|24`, `PYTHON\|3.8`, `PYTHON\|3.9`, `PYTHON\|3.10`, `PYTHON\|3.11`, `PYTHON\|3.12`, `PYTHON\|3.13` | No. Shown when `appType` = `functionAppLinux` and `isFlexConsumption` = `false` | Language runtime and version for a Linux function app. |
| `appSettings` | — | `multiLine` | — | — | No | App settings to set, as `-key value` pairs. Quote values that contain spaces. |
| `deploymentMethod` | — | `pickList` | `auto` | `auto`, `zipDeploy`, `runFromPackage` | Yes. Shown when `appType` is not empty and `isFlexConsumption` = `false` and `package` does not end with `.war` and `Package` does not end with `.jar` | `auto` lets the task choose. `zipDeploy` pushes a zip. `runFromPackage` runs the app straight from a read-only zip. |

## Outputs

| Output | Description |
|---|---|
| `WebAppApplicationUrl` | URL of the app that was deployed. Read it as `$(<stepName>.WebAppApplicationUrl)`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find the app, and the slot when `deployToSlotOrASE` is `true`. A flex consumption app has no slots.
3. Deploy `package` with `deploymentMethod`. A flex consumption app uses its own upload method.
4. On Linux, set `runtimeStack`. Apply `appSettings`.
5. Set `WebAppApplicationUrl`.

## Examples

Deploy a Linux function app:

```yaml
steps:
  - task: FunctionAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appType: functionAppLinux
      appName: contoso-orders-func
      package: $(Pipeline.Workspace)/drop/functions.zip
      runtimeStack: DOTNET-ISOLATED|8.0
      appSettings: -QueueName orders
```

Deploy to a flex consumption app:

```yaml
steps:
  - task: FunctionAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appType: functionAppLinux
      isFlexConsumption: true
      appName: contoso-events-func
      package: $(Pipeline.Workspace)/drop/events.zip
```

## Migrating

See [task-map](../migration/task-map.md).
