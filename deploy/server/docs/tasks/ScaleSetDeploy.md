# ScaleSetDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Updates a virtual machine scale set with a new OS disk image, and can set startup scripts that a script extension runs on each instance.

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
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection for the scale set. |
| `action` | — | `pickList` | `Update image` | `Update image`, `Configure application startup` | Yes | Swap in a new image, or only set the startup scripts. |
| `vmssName` | — | `string` | — | — | Yes | Name of the scale set. |
| `vmssOsType` | — | `pickList` | — | `Windows`, `Linux` | Yes | Operating system of the scale set. |
| `imageUrl` | — | `string` | — | — | Yes. Shown when `action` = `Update image` or `action` = `UpdateImage` | URL of the new disk image. A storage URL must be in the same region as the scale set. |
| `customScriptsDirectory` | — | `filePath` | — | — | No. Shown when `action` = `Configure application startup` or `action` = `Update image` or `action` = `UpdateImage` | Folder with the scripts the script extension runs on each instance. |
| `customScript` | — | `string` | — | — | No. Shown when `action` = `Configure application startup` or `action` = `Update image` or `action` = `UpdateImage` | Command the extension runs. It can call other scripts in the folder. |
| `customScriptArguments` | — | `string` | — | — | No. Shown when `action` = `Configure application startup` or `action` = `Update image` or `action` = `UpdateImage` | Arguments for that command. Variables, secrets among them, are allowed. |
| `customScriptsStorageAccount` | — | `string` | — | — | No. Shown when `action` = `Configure application startup` or `action` = `Update image` or `action` = `UpdateImage` | Storage account the scripts are uploaded to, for the extension to download. |
| `skipArchivingCustomScripts` | — | `boolean` | `false` | — | No | Upload the scripts as loose files instead of one archive. |

The conditions also name `UpdateImage`, which is not an allowed value of `action`. It is cloned from the source as it is.

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. With `customScriptsDirectory` set, archive the folder (unless `skipArchivingCustomScripts`), upload it to `customScriptsStorageAccount`, and set the script extension with `customScript` and `customScriptArguments`.
3. For `Update image`, set the scale set's image to `imageUrl`.
4. Roll the change out to the instances, and wait. A failed update fails the task.

## Examples

Roll out a new image with a startup script:

```yaml
steps:
  - task: ScaleSetDeploy@1
    inputs:
      cloudConnection: prod-cloud
      action: Update image
      vmssName: web-vmss
      vmssOsType: Linux
      imageUrl: $(machineImageUrl)
      customScriptsDirectory: $(Pipeline.Workspace)/startup
      customScript: ./start.sh
      customScriptsStorageAccount: contososcripts
```

## Migrating

See [task-map](../migration/task-map.md).
