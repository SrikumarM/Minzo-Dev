# CloudFileCopy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Copies files from the agent to a blob container in cloud storage. The source task could also copy onto the cloud's virtual machines by logging in to them over WinRM; that destination is not taken here. To put files on a machine, run the steps on an agent installed on that machine.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only, as at the source. Linux support: TBD. |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The cloud provider's PowerShell module and its storage copy tool on the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SourcePath` | — | `filePath` | — | — | Yes | File or folder to copy. Wildcards are allowed. |
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection for the storage account. |
| `Destination` | — | `pickList` | — | `CloudBlob` | Yes | Copy to a blob container. |
| `storage` | `StorageAccountRM` | `string` | — | — | Yes | Storage account to copy into. |
| `ContainerName` | — | `string` | — | — | Yes. Shown when `Destination` = `CloudBlob` | Blob container to copy into. It is created when missing. Use `container/folder` for a virtual folder. |
| `BlobPrefix` | — | `string` | — | — | No. Shown when `Destination` = `CloudBlob` | Prefix for the copied blob names, used as a virtual folder. |
| `AdditionalArgumentsForBlobCopy` | — | `multiLine` | — | — | No | Extra arguments for the copy tool when uploading to the container. |
| `CleanTargetBeforeCopy` | — | `boolean` | `false` | — | No | Empty the destination folder first. |

## Outputs

| Output | Description |
|---|---|
| `StorageContainerUri` | URI of the container the files went to. Set only for `CloudBlob`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Empty the destination folder when `CleanTargetBeforeCopy` is `true`.
3. Upload `SourcePath` to `storage`, into `ContainerName` under `BlobPrefix`, and set `StorageContainerUri`.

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

## Migrating

See [task-map](../migration/task-map.md).
