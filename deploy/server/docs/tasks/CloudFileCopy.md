# CloudFileCopy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Copies files from the agent to a blob container in cloud storage, or through that storage onto the cloud's Windows virtual machines.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only, as at the source. Linux support: TBD. |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Remote login | The `CloudVMs` destination logs in to the machines over WinRM, so the server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true` (same rule as the Gated tier). `CloudBlob` is not affected. |
| Automatic demands | The cloud provider's PowerShell module and its storage copy tool on the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SourcePath` | — | `filePath` | — | — | Yes | File or folder to copy. Wildcards are allowed. |
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection for the storage account and the machines. |
| `Destination` | — | `pickList` | — | `CloudBlob`, `CloudVMs` | Yes | Copy to a blob container (`CloudBlob`) or to virtual machines (`CloudVMs`). |
| `storage` | `StorageAccountRM` | `string` | — | — | Yes | Storage account to copy into. For machines, it is the staging area. |
| `ContainerName` | — | `string` | — | — | Yes. Shown when `Destination` = `CloudBlob` | Blob container to copy into. It is created when missing. Use `container/folder` for a virtual folder. |
| `BlobPrefix` | — | `string` | — | — | No. Shown when `Destination` = `CloudBlob` | Prefix for the copied blob names, used as a virtual folder. |
| `resourceGroup` | `EnvironmentNameRM` | `string` | — | — | Yes. Shown when `Destination` = `CloudVMs` | Resource group of the target machines. |
| `ResourceFilteringMethod` | — | `pickList` | `machineNames` | `machineNames`, `tags` | No. Shown when `Destination` = `CloudVMs` | Pick machines by name or by tag. |
| `MachineNames` | — | `string` | — | — | No. Shown when `Destination` = `CloudVMs` | Machine names or tags to target, comma-separated. Empty means every machine in the group. |
| `vmsAdminUserName` | — | `string` | — | — | Yes. Shown when `Destination` = `CloudVMs` | Admin account on the machines, such as `domain\user`. |
| `vmsAdminPassword` | — | `string` | — | — | Yes. Shown when `Destination` = `CloudVMs` | Password of that account. Use a secret variable. |
| `TargetPath` | — | `string` | — | — | Yes. Shown when `Destination` = `CloudVMs` | Folder on the machines to copy into, such as `C:\deploy`. Environment variables are allowed. |
| `AdditionalArgumentsForBlobCopy` | — | `multiLine` | — | — | No | Extra arguments for the copy tool when uploading to the container. |
| `AdditionalArgumentsForVMCopy` | — | `multiLine` | — | — | No. Shown when `Destination` = `CloudVMs` | Extra arguments for the copy tool when downloading onto the machines. |
| `enableCopyPrerequisites` | — | `boolean` | `false` | — | No. Shown when `Destination` = `CloudVMs` | Set up a WinRM HTTPS listener on port 5986 with a self-signed certificate, on machines that lack one. |
| `CopyFilesInParallel` | — | `boolean` | `true` | — | No. Shown when `Destination` = `CloudVMs` | Copy to all machines at once. |
| `CleanTargetBeforeCopy` | — | `boolean` | `false` | — | No | Empty the destination folder first. |
| `skipCACheck` | — | `boolean` | `true` | — | No. Shown when `Destination` = `CloudVMs` | Skip the certificate authority check on the WinRM HTTPS connection. Needed with self-signed certificates. |

## Outputs

| Output | Description |
|---|---|
| `StorageContainerUri` | URI of the container the files went to. Set only for `CloudBlob`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Upload `SourcePath` to `storage`: into `ContainerName` under `BlobPrefix` for `CloudBlob`, or into a temporary container for `CloudVMs`.
3. For `CloudBlob`, set `StorageContainerUri` and stop.
4. For `CloudVMs`, find the machines in `resourceGroup` by `MachineNames`. With `enableCopyPrerequisites`, set up their WinRM listeners.
5. On each machine, empty `TargetPath` when `CleanTargetBeforeCopy` is `true`, then download the files into it. Machines run in parallel when `CopyFilesInParallel` is `true`.
6. Delete the temporary container. A failure on any machine fails the task.

## Examples

Upload a static site to a container:

```yaml
steps:
  - task: CloudFileCopy@1
    name: upload
    inputs:
      SourcePath: $(Pipeline.Workspace)/site/*
      cloudConnection: prod-cloud
      Destination: CloudBlob
      storage: contosostatic
      ContainerName: web
      BlobPrefix: releases/$(Build.BuildNumber)
```

Copy files onto tagged virtual machines:

```yaml
steps:
  - task: CloudFileCopy@1
    inputs:
      SourcePath: $(Pipeline.Workspace)/drop
      cloudConnection: prod-cloud
      Destination: CloudVMs
      storage: contosostaging
      resourceGroup: rg-vms-prod
      ResourceFilteringMethod: tags
      MachineNames: role:web
      vmsAdminUserName: deploy
      vmsAdminPassword: $(VmPassword)
      TargetPath: C:\deploy\web
```

## Migrating

See [task-map](../migration/task-map.md).
