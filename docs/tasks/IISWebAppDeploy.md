# IISWebAppDeploy@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Deploys a zip package or a folder into a local IIS website or application, after taking a zip
backup of what is there. It runs on the target server's own agent, inside a deployment job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only |
| Requirements | IIS with `appcmd` on the agent machine. No other deployment tool is needed. |
| Rights | The agent's service account must be able to manage IIS app pools and write to the site folder and the backup folder. |
| Where it runs | Locally on the target, usually in a deployment job against an environment `virtualMachine` resource. |
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `websiteName` | string | — | An existing IIS site | Yes | Site to deploy into. |
| `virtualApplication` | string | TBD | An application path under the site, for example `/api` | No | Deploy into this application's folder instead of the site root. |
| `package` | filePath | — | A `.zip` file or a folder | Yes | What to deploy. |
| `takeAppOffline` | boolean | TBD | `true`, `false` | No | Write `app_offline.htm` during the deployment. |
| `removeAdditionalFiles` | boolean | TBD | `true`, `false` | No | Delete files in the target that are not in the package. |
| `excludeFilesFromAppData` | boolean | TBD | `true`, `false` | No | Leave the `App_Data` folder untouched. |
| `xmlTransformation` | TBD | TBD | TBD | No | Apply XDT transforms to the deployed configs. |
| `xmlVariableSubstitution` | TBD | TBD | TBD | No | Substitute variables into the deployed XML configs. |
| `jsonVariableSubstitution` | multiLine | TBD | File patterns, one per line | No | JSON files to substitute variables into, for example `appsettings.json`. |
| `backupPath` | filePath | TBD | — | TBD | Folder for backup zips. Behaviour when it is not set: TBD. |
| `retainBackups` | int | TBD | `1` or more | No | Number of newest backups to keep in `backupPath`. Older ones are deleted. |

The transform and substitution inputs use the `FileTransform@1` engine. See
[FileTransform.md](FileTransform.md).

## Outputs

| Output | Description |
|---|---|
| `backupFile` | Full path of the backup zip this run created. Read it as `$(<stepName>.backupFile)`. |

## Behaviour

Before step 1, the task looks up the site (and the application, when `virtualApplication` is
set) to find its physical folder and app pool. A site or application that does not exist fails
the task before anything changes.

1. **Back up.** Zip the target folder into `backupPath`. Delete all but the newest
   `retainBackups` zips. Set `backupFile`. The backup file name format: TBD.
2. **Take the app offline.** With `takeAppOffline: true`, write `app_offline.htm` into the
   target folder.
3. **Stop the app pool** with `appcmd`, and wait until it has stopped. The wait limit: TBD.
4. **Sync the files** from `package` into the target folder. A zip is unpacked first.
   - New and changed files are copied.
   - With `removeAdditionalFiles: true`, files that are not in the package are deleted.
     `app_offline.htm` stays until step 6.
   - With `excludeFilesFromAppData: true`, `App_Data` is neither changed nor deleted.
5. **Apply the transforms** chosen by `xmlTransformation`, `xmlVariableSubstitution` and
   `jsonVariableSubstitution` to the deployed files.
6. **Start the app pool** and remove `app_offline.htm`.

A failure in any step fails the task and stops at that step. Whether the task restores the
backup by itself on failure: TBD. The supported rollback is the deployment's `on.failure` hook,
with `IISWebAppManage@1` and `action: restoreBackup` (see the second example).

An app pool shared with other sites stops for all of them during steps 3 to 6.

## Examples

Deploy with a backup and JSON settings (task-only deploy template):

```yaml
steps:
  - task: IISWebAppDeploy@1
    displayName: Deploy MyProdDotNetApp
    name: iis
    inputs:
      websiteName: MyProdDotNetApp
      package: $(Pipeline.Workspace)/drop/MyProdDotNetApp.zip
      takeAppOffline: true
      removeAdditionalFiles: true
      jsonVariableSubstitution: appsettings.json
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
            - task: IISWebAppDeploy@1
              name: iis
              inputs:
                websiteName: MyProdDotNetApp
                package: $(Pipeline.Workspace)/drop/MyProdDotNetApp.zip
                takeAppOffline: true
                removeAdditionalFiles: true
                excludeFilesFromAppData: true
                backupPath: D:\ci-backups\MyProdDotNetApp
                retainBackups: 5
        on:
          failure:
            steps:
              # on.failure runs as its own dispatch, so it uses the backup folder,
              # not $(iis.backupFile). How restoreBackup picks a zip from a folder: TBD.
              - task: IISWebAppManage@1
                displayName: Restore last backup
                inputs:
                  action: restoreBackup
                  websiteName: MyProdDotNetApp
                  backupPath: D:\ci-backups\MyProdDotNetApp
```

Deploy a folder into an application under a site:

```yaml
steps:
  - task: IISWebAppDeploy@1
    inputs:
      websiteName: Intranet
      virtualApplication: /reports
      package: $(Pipeline.Workspace)/reports-site
      takeAppOffline: true
      backupPath: D:\ci-backups\Intranet-reports
      retainBackups: 3
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
