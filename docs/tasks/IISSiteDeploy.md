# IISSiteDeploy@1

> Status: implemented in milestone M12. The Web Deploy inputs `SetParametersFile` and
> `AdditionalArguments` are compile errors (TD-70).

> Tier: T1. Implemented in v1.

## Purpose

Deploys a zip package or a folder into a local IIS website or application, after taking a zip
backup of what is there. It runs on the target server's own agent, inside a deployment job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only |
| Requirements | IIS with `appcmd` on the agent machine. The task copies the files itself, so Web Deploy is not used. |
| Rights | The agent's service account must be able to manage IIS app pools and write to the site folder and the backup folder. |
| Where it runs | Locally on the target, usually in a deployment job against an environment `virtualMachine` resource. |
| Automatic demands | `Agent.OS -equals Windows`. The server adds it to every dispatch of a job with this step that any agent of its pool may claim. A dispatch pinned to one deployment target gets no added demand: a target that is not Windows fails at the step, with "task 'IISSiteDeploy' runs only on Windows agents", instead of waiting. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `WebSiteName` | — | string | — | — | Yes | Existing IIS site to deploy into. |
| `VirtualApplication` | — | string | — | — | No | Existing application under the site, for example `/api`. When set, the task deploys into that application's folder instead of the site root. |
| `Package` | — | filePath | `$(System.DefaultWorkingDirectory)\**\*.zip` | — | Yes | Zip package or folder to deploy. Wildcards are allowed, and the pattern must match exactly one item. |
| `SetParametersFile` | — | filePath | — | — | No | Web Deploy `SetParameters.xml` whose values fill the package's declared parameters. Not supported in v1, because the task has no Web Deploy engine: setting it is a compile error (TD-70). |
| `RemoveAdditionalFilesFlag` | — | boolean | `false` | — | No | Delete files in the target folder that the package does not contain. |
| `ExcludeFilesFromAppDataFlag` | — | boolean | `false` | — | No | Leave the `App_Data` folder untouched: nothing in it is changed or deleted. |
| `TakeAppOfflineFlag` | — | boolean | `false` | — | No | Put `app_offline.htm` in the target folder for the length of the deployment. |
| `AdditionalArguments` | — | string | — | — | No | Extra Web Deploy arguments, such as `-disableLink:AppPoolExtension`. Not supported in v1, because the task has no Web Deploy engine: setting it is a compile error (TD-70). |
| `XmlTransformation` | — | boolean | `false` | — | No | Apply the `*.Release.config` and `*.<environment>.config` XDT transforms to their base `.config` files. Runs before substitution. |
| `XmlVariableSubstitution` | — | boolean | `false` | — | No | Replace the values of `appSettings`, `applicationSettings` and `connectionStrings` entries, and of `parameters.xml`, with variables of the same name. |
| `JSONFiles` | — | multiLine | — | — | No | JSON files to substitute variables into, one per line, relative to the package root. A variable named with dots, such as `Data.DefaultConnection.ConnectionString`, sets a nested key. |
| `backupPath` | — | filePath | — | — | No | *Extension.* Folder that receives the backup zip of the target folder. When it is not set, no backup is taken. |
| `retainBackups` | — | int | `5` | `1` or more | No | *Extension.* Number of newest backup zips of this site or application to keep in `backupPath`. Older ones are deleted; other files in the folder stay. |

`XmlTransformation`, `XmlVariableSubstitution` and `JSONFiles` use the `ConfigTransform@1`
engine. See [ConfigTransform.md](ConfigTransform.md).

## Outputs

| Output | Description |
|---|---|
| `backupFile` | *Extension.* Full path of the backup zip this run created. Empty when no backup was taken. Read it as `$(<stepName>.backupFile)`. |
| `changed` | *Extension.* `true` when the file sync copied or deleted a file or a transform changed a file, otherwise `false`. The backup and `app_offline.htm` do not count. Read it as `$(<stepName>.changed)`. |

## Behaviour

Before step 1, the task looks up the site (and the application, when `VirtualApplication` is
set) to find its physical folder and app pool. A site or application that does not exist fails
the task before anything changes. `Package` must match exactly one zip file or folder. A zip
package is extracted to a temporary folder before step 1, so a broken zip fails the task
before the site changes.

1. **Back up.** When `backupPath` is set, zip the target folder into it, as
   `<site>[_<app>]_<yyyyMMdd-HHmmss>.zip` with the time in UTC; an application's path joins
   the name with `_` for each `/`. Delete all but the newest `retainBackups` zips of that
   name. Set `backupFile`.
2. **Take the app offline.** With `TakeAppOfflineFlag: true`, write `app_offline.htm` into the
   target folder.
3. **Stop the app pool** with `appcmd`, and wait up to 60 seconds until it has stopped. A pool
   that is stopped already is left as it is.
4. **Sync the files** from `Package` into the target folder.
   - A file whose size or modification time differs is copied, with its modification time
     kept, so an unchanged file is skipped on the next deployment.
   - With `RemoveAdditionalFilesFlag: true`, files that are not in the package are deleted.
     `app_offline.htm` stays until step 6.
   - With `ExcludeFilesFromAppDataFlag: true`, `App_Data` is neither changed nor deleted.
   - Folder links are not followed.
   - A file that step 5 transforms no longer matches the package, so it is copied again, and
     `changed` is `true`, on every deployment that has transforms.
5. **Apply the transforms** to the deployed files, with the
   [ConfigTransform](ConfigTransform.md) engine, in this order:
   - `XmlTransformation`: XDT transforms. `<environment>` is `$(Environment.Name)`. Outside a
     deployment job that variable is empty, and only the `*.Release.config` transforms apply.
   - `XmlVariableSubstitution`: XML config values, in every `*.config` file and
     `parameters.xml`.
   - `JSONFiles`: JSON values.
6. **Start the app pool**, waiting up to 60 seconds, and remove `app_offline.htm`.

A failure in any step fails the task and stops at that step. The task does not restore the
backup by itself, so a failed deployment can leave the site offline: `app_offline.htm` in
place and the app pool stopped. The supported rollback is the deployment's `on.failure` hook,
with `IISSiteManage@1` and `ActionIISWebsite: RestoreBackup` (see the second example), which
also removes the `app_offline.htm` a failed deployment left.

An app pool shared with other sites stops for all of them during steps 3 to 6.

## Examples

Deploy with a backup and JSON settings (task-only deploy template):

```yaml
steps:
  - task: IISSiteDeploy@1
    displayName: Deploy MyProdDotNetApp
    name: iis
    inputs:
      WebSiteName: MyProdDotNetApp
      Package: $(Pipeline.Workspace)/drop/MyProdDotNetApp.zip
      TakeAppOfflineFlag: true
      RemoveAdditionalFilesFlag: true
      JSONFiles: appsettings.json
      backupPath: D:\ci-backups\MyProdDotNetApp
      retainBackups: 5
  - powershell: Write-Host "Backup at $(iis.backupFile)"
```

Rolling deployment to the IIS fleet, with a rollback hook:

```yaml
jobs:
  - deployment: DeployIIS
    environment:
      name: production
      resourceType: virtualMachine
      tags: iis,web
    strategy:
      rolling:
        maxParallel: 1
        deploy:
          steps:
            - task: IISSiteDeploy@1
              name: iis
              inputs:
                WebSiteName: MyProdDotNetApp
                Package: $(Pipeline.Workspace)/drop/MyProdDotNetApp.zip
                TakeAppOfflineFlag: true
                RemoveAdditionalFilesFlag: true
                ExcludeFilesFromAppDataFlag: true
                XmlTransformation: true
                backupPath: D:\ci-backups\MyProdDotNetApp
                retainBackups: 5
        on:
          failure:
            steps:
              # on.failure runs as its own dispatch, so it uses the backup folder,
              # not $(iis.backupFile). RestoreBackup restores the newest zip in it.
              - task: IISSiteManage@1
                displayName: Restore last backup
                inputs:
                  IISDeploymentType: IISWebsite
                  ActionIISWebsite: RestoreBackup
                  StartStopWebsiteName: MyProdDotNetApp
                  backupPath: D:\ci-backups\MyProdDotNetApp
```

## Migrating

See [task-map](../migration/task-map.md).
