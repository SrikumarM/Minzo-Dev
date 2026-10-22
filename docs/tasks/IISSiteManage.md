# IISSiteManage@1

> Status: implemented in milestone M12.

> Tier: T1. Implemented in v1.

## Purpose

Creates and updates IIS websites, applications, virtual directories and app pools on the local
machine. It also starts, stops and recycles them, and restores a site from a backup zip made by
`IISSiteDeploy@1`. It runs on the target server's own agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only |
| Requirements | IIS on the agent machine, or `EnableIIS: true` to install it. |
| Rights | The agent's service account must be able to manage IIS sites and app pools, and to write to the site folders. `EnableIIS` needs local admin rights. |
| Where it runs | Locally on the target, usually in a deployment job against an environment `virtualMachine` resource. |
| Automatic demands | `Agent.OS -equals Windows`. The server adds it to every dispatch of a job with this step that any agent of its pool may claim. A dispatch pinned to one deployment target gets no added demand: a target that is not Windows fails at the step, with "task 'IISSiteManage' runs only on Windows agents", instead of waiting. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`IISDeploymentType` picks the kind of object. Each kind has its own group of inputs, and only
that group applies.

| `IISDeploymentType` | Inputs that apply |
|---|---|
| `IISWebsite` | `ActionIISWebsite`, then `StartStopWebsiteName` and `backupPath`, or the `Website...` and `...ForWebsite` inputs, `AddBinding` and `Bindings` |
| `IISWebApplication` | The `...ForApplication` inputs and `ApplicationPhysicalPathAuth` |
| `IISVirtualDirectory` | The `...ForVD` inputs and `VDPhysicalPathAuth` |
| `IISApplicationPool` | `ActionIISApplicationPool`, then `StartStopRecycleAppPoolName`, or `AppPoolName`, `DotNetVersion`, `PipeLineMode`, `AppPoolIdentity`, `AppPoolUsername` and `AppPoolPassword` |

`EnableIIS` and `AppCmdCommands` apply to every kind.

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `EnableIIS` | — | boolean | `false` | — | No | Install the IIS role and its management tools first, when they are missing. The agent's account needs admin rights. |
| `IISDeploymentType` | — | pickList | `IISWebsite` | `IISWebsite`, `IISWebApplication`, `IISVirtualDirectory`, `IISApplicationPool` | Yes | Kind of IIS object to act on. It decides which of the other inputs apply. |
| `ActionIISWebsite` | — | pickList | `CreateOrUpdateWebsite` | `CreateOrUpdateWebsite`, `StartWebsite`, `StopWebsite`, `RestoreBackup` (*extension*) | When `IISDeploymentType` = `IISWebsite` | Action on a website. `RestoreBackup` puts back a backup zip made by `IISSiteDeploy@1`. |
| `ActionIISApplicationPool` | — | pickList | `CreateOrUpdateAppPool` | `CreateOrUpdateAppPool`, `StartAppPool`, `StopAppPool`, `RecycleAppPool` | When `IISDeploymentType` = `IISApplicationPool` | Action on an application pool. |
| `StartStopWebsiteName` | — | string | — | — | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `StartWebsite`, `StopWebsite` or `RestoreBackup` (*extension*) | Site to start, stop, or restore from a backup. |
| `backupPath` | — | filePath | — | — | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `RestoreBackup` | *Extension.* Backup zip to restore, or a folder of backup zips made by `IISSiteDeploy@1`. |
| `WebsiteName` | — | string | — | — | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` | Site to create or update. |
| `WebsitePhysicalPath` | — | filePath | `%SystemDrive%\inetpub\wwwroot` | — | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` | Folder that the site serves. |
| `WebsitePhysicalPathAuth` | — | pickList | `WebsiteUserPassThrough` | `WebsiteUserPassThrough`, `WebsiteWindowsAuth` | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` | How IIS reaches the site folder: as the app's own identity (pass-through) or as a named Windows account. |
| `WebsiteAuthUserName` | — | string | — | — | When `WebsitePhysicalPathAuth` = `WebsiteWindowsAuth` and `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` | Windows account that IIS uses to reach the site folder. |
| `WebsiteAuthUserPassword` | — | string | — | — | No. Shown when `WebsitePhysicalPathAuth` = `WebsiteWindowsAuth` and `ActionIISWebsite` = `CreateOrUpdateWebsite` | Password of that account. Pass it as a secret variable. |
| `AddBinding` | — | boolean | `false` | — | No. Shown when `ActionIISWebsite` = `CreateOrUpdateWebsite` | Set the site's bindings from `Bindings`. The listed bindings replace all of the site's bindings. |
| `Bindings` | — | multiLine | — | — | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `AddBinding` = `true` | JSON object with a `bindings` list. Each entry has `protocol`, `ipAddress`, `hostname`, `port`, `sslThumbprint` and `sniFlag`; `protocol` and `port` are required. An empty `ipAddress` or `All Unassigned` means every address. |
| `CreateOrUpdateAppPoolForWebsite` | — | boolean | `false` | — | No. Shown when `ActionIISWebsite` = `CreateOrUpdateWebsite` | Also create or update an app pool and run the site in it. |
| `ConfigureAuthenticationForWebsite` | — | boolean | `false` | — | No. Shown when `ActionIISWebsite` = `CreateOrUpdateWebsite` | Set the site's anonymous, basic and Windows authentication switches. |
| `AppPoolNameForWebsite` | — | string | — | — | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `CreateOrUpdateAppPoolForWebsite` = `true` | Name of the site's app pool. |
| `DotNetVersionForWebsite` | — | pickList | `v4.0` | `v4.0`, `v2.0`, `No Managed Code` | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `CreateOrUpdateAppPoolForWebsite` = `true` | CLR version of the site's app pool. `No Managed Code` runs no CLR. |
| `PipeLineModeForWebsite` | — | pickList | `Integrated` | `Integrated`, `Classic` | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `CreateOrUpdateAppPoolForWebsite` = `true` | Managed pipeline mode of the site's app pool. |
| `AppPoolIdentityForWebsite` | — | pickList | `ApplicationPoolIdentity` | `ApplicationPoolIdentity`, `LocalService`, `LocalSystem`, `NetworkService`, `SpecificUser` | When `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `CreateOrUpdateAppPoolForWebsite` = `true` | Account that the site's app pool runs as. |
| `AppPoolUsernameForWebsite` | — | string | — | — | When `AppPoolIdentityForWebsite` = `SpecificUser` and `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `CreateOrUpdateAppPoolForWebsite` = `true` | User name for the `SpecificUser` identity. |
| `AppPoolPasswordForWebsite` | — | string | — | — | No. Shown when `AppPoolIdentityForWebsite` = `SpecificUser` and `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `CreateOrUpdateAppPoolForWebsite` = `true` | Password for the `SpecificUser` identity. Pass it as a secret variable. |
| `AnonymousAuthenticationForWebsite` | — | boolean | `false` | — | No. Shown when `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `ConfigureAuthenticationForWebsite` = `true` | Turn anonymous authentication on for the site. |
| `BasicAuthenticationForWebsite` | — | boolean | `false` | — | No. Shown when `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `ConfigureAuthenticationForWebsite` = `true` | Turn basic authentication on for the site. |
| `WindowsAuthenticationForWebsite` | — | boolean | `true` | — | No. Shown when `IISDeploymentType` = `IISWebsite` and `ActionIISWebsite` = `CreateOrUpdateWebsite` and `ConfigureAuthenticationForWebsite` = `true` | Turn Windows authentication on for the site. |
| `ParentWebsiteNameForVD` | — | string | — | — | When `IISDeploymentType` = `IISVirtualDirectory` | Site that the virtual directory belongs to. |
| `VirtualPathForVD` | — | string | — | — | When `IISDeploymentType` = `IISVirtualDirectory` | Virtual path of the directory, for example `/assets` or `/app/assets`. |
| `PhysicalPathForVD` | — | filePath | `%SystemDrive%\inetpub\wwwroot` | — | When `IISDeploymentType` = `IISVirtualDirectory` | Folder that the virtual directory maps to. |
| `VDPhysicalPathAuth` | — | pickList | `VDUserPassThrough` | `VDUserPassThrough`, `VDWindowsAuth` | No. Shown when `IISDeploymentType` = `IISVirtualDirectory` | How IIS reaches the directory's folder: pass-through or a named Windows account. |
| `VDAuthUserName` | — | string | — | — | When `VDPhysicalPathAuth` = `VDWindowsAuth` and `IISDeploymentType` = `IISVirtualDirectory` | Windows account for the directory's folder. |
| `VDAuthUserPassword` | — | string | — | — | No. Shown when `VDPhysicalPathAuth` = `VDWindowsAuth` and `IISDeploymentType` = `IISVirtualDirectory` | Password of that account. Pass it as a secret variable. |
| `ParentWebsiteNameForApplication` | — | string | — | — | When `IISDeploymentType` = `IISWebApplication` | Site that the application belongs to. |
| `VirtualPathForApplication` | — | string | — | — | When `IISDeploymentType` = `IISWebApplication` | Virtual path of the application, for example `/api`. |
| `PhysicalPathForApplication` | — | filePath | `%SystemDrive%\inetpub\wwwroot` | — | When `IISDeploymentType` = `IISWebApplication` | Folder that the application serves. |
| `ApplicationPhysicalPathAuth` | — | pickList | `ApplicationUserPassThrough` | `ApplicationUserPassThrough`, `ApplicationWindowsAuth` | No. Shown when `IISDeploymentType` = `IISWebApplication` | How IIS reaches the application's folder: pass-through or a named Windows account. |
| `ApplicationAuthUserName` | — | string | — | — | When `ApplicationPhysicalPathAuth` = `ApplicationWindowsAuth` and `IISDeploymentType` = `IISWebApplication` | Windows account for the application's folder. |
| `ApplicationAuthUserPassword` | — | string | — | — | No. Shown when `ApplicationPhysicalPathAuth` = `ApplicationWindowsAuth` and `IISDeploymentType` = `IISWebApplication` | Password of that account. Pass it as a secret variable. |
| `CreateOrUpdateAppPoolForApplication` | — | boolean | `false` | — | No. Shown when `IISDeploymentType` = `IISWebApplication` | Also create or update an app pool and run the application in it. |
| `AppPoolNameForApplication` | — | string | — | — | When `IISDeploymentType` = `IISWebApplication` and `CreateOrUpdateAppPoolForApplication` = `true` | Name of the application's app pool. |
| `DotNetVersionForApplication` | — | pickList | `v4.0` | `v4.0`, `v2.0`, `No Managed Code` | When `IISDeploymentType` = `IISWebApplication` and `CreateOrUpdateAppPoolForApplication` = `true` | CLR version of the application's app pool. |
| `PipeLineModeForApplication` | — | pickList | `Integrated` | `Integrated`, `Classic` | When `IISDeploymentType` = `IISWebApplication` and `CreateOrUpdateAppPoolForApplication` = `true` | Managed pipeline mode of the application's app pool. |
| `AppPoolIdentityForApplication` | — | pickList | `ApplicationPoolIdentity` | `ApplicationPoolIdentity`, `LocalService`, `LocalSystem`, `NetworkService`, `SpecificUser` | When `IISDeploymentType` = `IISWebApplication` and `CreateOrUpdateAppPoolForApplication` = `true` | Account that the application's app pool runs as. |
| `AppPoolUsernameForApplication` | — | string | — | — | When `AppPoolIdentityForApplication` = `SpecificUser` and `IISDeploymentType` = `IISWebApplication` and `CreateOrUpdateAppPoolForApplication` = `true` | User name for the `SpecificUser` identity. |
| `AppPoolPasswordForApplication` | — | string | — | — | No. Shown when `AppPoolIdentityForApplication` = `SpecificUser` and `IISDeploymentType` = `IISWebApplication` and `CreateOrUpdateAppPoolForApplication` = `true` | Password for the `SpecificUser` identity. Pass it as a secret variable. |
| `AppPoolName` | — | string | — | — | When `IISDeploymentType` = `IISApplicationPool` and `ActionIISApplicationPool` = `CreateOrUpdateAppPool` | App pool to create or update. |
| `DotNetVersion` | — | pickList | `v4.0` | `v4.0`, `v2.0`, `No Managed Code` | When `IISDeploymentType` = `IISApplicationPool` and `ActionIISApplicationPool` = `CreateOrUpdateAppPool` | CLR version of the app pool. |
| `PipeLineMode` | — | pickList | `Integrated` | `Integrated`, `Classic` | When `IISDeploymentType` = `IISApplicationPool` and `ActionIISApplicationPool` = `CreateOrUpdateAppPool` | Managed pipeline mode of the app pool. |
| `AppPoolIdentity` | — | pickList | `ApplicationPoolIdentity` | `ApplicationPoolIdentity`, `LocalService`, `LocalSystem`, `NetworkService`, `SpecificUser` | When `IISDeploymentType` = `IISApplicationPool` and `ActionIISApplicationPool` = `CreateOrUpdateAppPool` | Account that the app pool runs as. |
| `AppPoolUsername` | — | string | — | — | When `AppPoolIdentity` = `SpecificUser` and `IISDeploymentType` = `IISApplicationPool` and `ActionIISApplicationPool` = `CreateOrUpdateAppPool` | User name for the `SpecificUser` identity. |
| `AppPoolPassword` | — | string | — | — | No. Shown when `AppPoolIdentity` = `SpecificUser` and `ActionIISApplicationPool` = `CreateOrUpdateAppPool` | Password for the `SpecificUser` identity. Pass it as a secret variable. |
| `StartStopRecycleAppPoolName` | — | string | — | — | When `IISDeploymentType` = `IISApplicationPool` and `ActionIISApplicationPool` = `StartAppPool`, `StopAppPool` or `RecycleAppPool` | App pool to start, stop or recycle. |
| `AppCmdCommands` | — | multiLine | — | — | No | Extra `appcmd.exe` command lines, one per line. They run after the main action. |

## Outputs

None.

## Behaviour

1. With `EnableIIS: true`, install IIS and its management tools with `dism` when `appcmd.exe`
   is missing. When `dism` exits with code 3010, Windows wants a restart to finish: the task
   logs a warning and goes on, and the restart is left to the operator. Any other non-zero
   exit code fails the task.
2. Check that the inputs that the chosen kind and action need are present. The compiler
   reports a missing literal input; at run time a missing input fails the task before any
   change.
3. **Create or update** (`CreateOrUpdateWebsite`, `CreateOrUpdateAppPool`,
   `IISWebApplication`, `IISVirtualDirectory`): create the object with `appcmd add` when it
   does not exist. Otherwise update only the settings that the inputs give, with
   `appcmd set`. Settings that the inputs do not mention are left as they are.
   - A website or application with `CreateOrUpdateAppPoolFor...: true` also gets its app pool
     created or updated, and is assigned to it.
   - A website with `AddBinding: true` gets the bindings in `Bindings`. They replace every
     binding of the site, so list them all. A binding with `sniFlag: true` gets the SNI flag,
     and an `https` binding with `sslThumbprint` gets its certificate, from the machine's
     `MY` store, bound with `netsh http`.
   - A website with `ConfigureAuthenticationForWebsite: true` gets the three authentication
     switches set.
   - Passwords on the command lines go through the secret masker before a line reaches the
     log.
4. **Start, stop, recycle**: change the state of the site or app pool with `appcmd`. Start
   and stop wait up to 30 seconds for the new state, and do nothing when the object is in it
   already. Recycle does not wait.
5. **`RestoreBackup`** (*extension*):
   - When `backupPath` is a zip file, restore that file. When it is a folder, restore the
     newest backup of the site in it, by the time in its `<site>_<yyyyMMdd-HHmmss>.zip` name.
     Backups of other sites and of applications in the same folder are never picked.
   - The zip is extracted to a temporary folder first. Then the task stops the site's app pool,
     waiting up to 30 seconds, makes the site's root folder hold exactly the zip's files,
     removes an `app_offline.htm` the zip does not hold, and starts the app pool again.
   - The action restores the root folder of `StartStopWebsiteName`. A backup of an
     application under a site cannot be put back into the application's folder with it.
6. Run each line of `AppCmdCommands` with `appcmd.exe`, after the main action. A non-zero
   exit code fails the task.
7. The task fails when the site or app pool does not exist (for actions other than create or
   update), or when IIS rejects the change.

## Examples

Make sure the app pool and site exist before deploying:

```yaml
preDeploy:
  steps:
    - task: IISSiteManage@1
      displayName: App pool
      inputs:
        IISDeploymentType: IISApplicationPool
        ActionIISApplicationPool: CreateOrUpdateAppPool
        AppPoolName: MyProdDotNetApp
        DotNetVersion: No Managed Code
        PipeLineMode: Integrated
    - task: IISSiteManage@1
      displayName: Website
      inputs:
        IISDeploymentType: IISWebsite
        ActionIISWebsite: CreateOrUpdateWebsite
        WebsiteName: MyProdDotNetApp
        WebsitePhysicalPath: D:\sites\MyProdDotNetApp
        AddBinding: true
        Bindings: |
          { "bindings": [ { "protocol": "http", "ipAddress": "All Unassigned", "hostname": "", "port": "8080", "sslThumbprint": "", "sniFlag": false } ] }
```

Start the app pool when traffic is routed, and roll back a failed target from its backups:

```yaml
routeTraffic:
  steps:
    - task: IISSiteManage@1
      displayName: Start app pool
      inputs:
        IISDeploymentType: IISApplicationPool
        ActionIISApplicationPool: StartAppPool
        StartStopRecycleAppPoolName: MyProdDotNetApp
on:
  failure:
    steps:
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
