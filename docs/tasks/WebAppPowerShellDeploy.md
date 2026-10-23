# WebAppPowerShellDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.
>
> Kept for completeness only. This task is not planned. Use `WebAppDeploy@1` instead.

## Purpose

Deploys a web deployment package to a web app through the classic (pre-resource-manager) cloud interface, using the provider's PowerShell module.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The cloud provider's PowerShell module on the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `ConnectedServiceName` | — | `connection:cloud` | — | — | Yes | Cloud connection of the classic kind. |
| `WebSiteLocation` | — | `string` | — | — | Yes | Region of the web app. |
| `WebSiteName` | — | `string` | — | — | Yes | Name of the web app. |
| `Slot` | — | `string` | — | — | No | Deployment slot. Empty means production. |
| `Package` | — | `filePath` | — | — | Yes | Path to the web deployment package. |
| `doNotDelete` | — | `boolean` | `false` | — | No | Keep files on the web app that are not in the package. |
| `AdditionalArguments` | — | `string` | — | — | No | Extra arguments for the deployment command. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find the web app `WebSiteName` in `WebSiteLocation`, and the `Slot` when set.
3. Publish `Package` to it. With `doNotDelete: true`, extra files on the app stay.

## Examples

Deploy a package to a classic web app (prefer `WebAppDeploy@1`):

```yaml
steps:
  - task: WebAppPowerShellDeploy@1
    inputs:
      ConnectedServiceName: classic-cloud
      WebSiteLocation: West Europe
      WebSiteName: contoso-legacy
      Package: $(Pipeline.Workspace)/drop/site.zip
      doNotDelete: true
```

## Migrating

See [task-map](../migration/task-map.md).
