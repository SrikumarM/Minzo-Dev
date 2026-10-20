# IISWebAppManage@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Creates and updates IIS websites, app pools and virtual directories on the local machine,
starts, stops and recycles them, and restores a site from a backup zip. It runs on the target
server's own agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only |
| Requirements | IIS on the agent machine. |
| Rights | The agent's service account must be able to manage IIS sites and app pools, and to write to the site folders. |
| Where it runs | Locally on the target, usually in a deployment job against an environment `virtualMachine` resource. |
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `action` | pickList | — | See the action table below | Yes | What to do. |
| `websiteName` | string | — | — | For the website actions, `createOrUpdateVirtualDirectory` and `restoreBackup` | Site to act on. |
| `physicalPath` | filePath | TBD | — | For `createOrUpdateWebsite` and `createOrUpdateVirtualDirectory`: TBD | Folder that the site or virtual directory serves. |
| `bindings` | TBD | TBD | Format TBD | No | Site bindings (protocol, address, port, host name) for `createOrUpdateWebsite`. |
| `appPoolName` | string | — | — | For the app-pool actions | App pool to act on. Whether `createOrUpdateWebsite` also assigns it to the site: TBD. |
| `dotNetVersion` | TBD | TBD | TBD | No | .NET CLR version of the app pool. |
| `pipeLineMode` | pickList | TBD | `Integrated`, `Classic` | No | Managed pipeline mode of the app pool. |
| `identity` | TBD | TBD | TBD | No | Identity the app pool runs as. |
| `backupPath` | filePath | — | A backup zip or a backup folder | For `restoreBackup` | Backup to restore. |

### Actions

| `action` | Inputs it uses | Effect |
|---|---|---|
| `createOrUpdateWebsite` | `websiteName`, `physicalPath`, `bindings`, `appPoolName` | Creates the site, or updates it when it exists. |
| `createOrUpdateAppPool` | `appPoolName`, `dotNetVersion`, `pipeLineMode`, `identity` | Creates the app pool, or updates it when it exists. |
| `createOrUpdateVirtualDirectory` | `websiteName`, `physicalPath` | Creates or updates a virtual directory under the site. The input that names the virtual path is not in the input list yet: TBD. |
| `startWebsite` | `websiteName` | Starts the site. |
| `stopWebsite` | `websiteName` | Stops the site. |
| `startAppPool` | `appPoolName` | Starts the app pool. |
| `stopAppPool` | `appPoolName` | Stops the app pool. |
| `recycleAppPool` | `appPoolName` | Recycles the app pool. |
| `restoreBackup` | `websiteName`, `backupPath` | Replaces the site's files with the contents of a backup zip made by `IISWebAppDeploy@1`. |

## Outputs

None.

## Behaviour

1. Check that the inputs the chosen `action` needs are present. A missing input fails the
   task.
2. For the `createOrUpdate...` actions, create the object when it does not exist. Otherwise
   update its settings to match the inputs. Settings that the inputs do not mention are left
   as they are (TBD).
3. For the start, stop and recycle actions, change the state of the site or app pool. Whether
   the task waits for the new state, and for how long: TBD.
4. For `restoreBackup`:
   - When `backupPath` is a zip file, restore that file. When it is a folder, which zip is
     chosen (for example the newest): TBD.
   - Whether the task stops and restarts the app pool around the restore: TBD.
5. The task fails when the site or app pool does not exist (for actions other than
   `createOrUpdate...`), or when IIS rejects the change.

## Examples

Make sure the app pool and site exist before deploying:

```yaml
preDeploy:
  steps:
    - task: IISWebAppManage@1
      displayName: App pool
      inputs:
        action: createOrUpdateAppPool
        appPoolName: MyProdDotNetApp
        pipeLineMode: Integrated
    - task: IISWebAppManage@1
      displayName: Website
      inputs:
        action: createOrUpdateWebsite
        websiteName: MyProdDotNetApp
        physicalPath: D:\sites\MyProdDotNetApp
        appPoolName: MyProdDotNetApp
```

Start the app pool when traffic is routed (from the IIS deploy template):

```yaml
routeTraffic:
  steps:
    - task: IISWebAppManage@1
      displayName: Start app pool
      inputs:
        action: startAppPool
        appPoolName: MyProdDotNetApp
```

Roll back a failed target from its backups:

```yaml
on:
  failure:
    steps:
      - task: IISWebAppManage@1
        displayName: Restore last backup
        inputs:
          action: restoreBackup
          websiteName: MyProdDotNetApp
          backupPath: D:\ci-backups\MyProdDotNetApp
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
