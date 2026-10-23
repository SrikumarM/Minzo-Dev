# IISRemoteDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `allowRemoteLoginTasks`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin enables `allowRemoteLoginTasks`. Prefer a deployment job that runs on the target's own agent.

> Its source is deprecated, and this task is kept for completeness. Use `IISSiteDeploy@1` and `IISSiteManage@1` in a deployment job instead.

## Purpose

Deploys a Web Deploy package to IIS on a list of remote Windows machines over WinRM. It can
create or update the site, its binding and its app pool on each machine first.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. The targets run WinRM, IIS and Web Deploy. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `allowRemoteLoginTasks` must be on. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `EnvironmentName` | — | string | — | — | Yes | Target machines, comma-separated, as `host` or `host:port`. A variable that holds the list also works. |
| `AdminUserName` | — | string | — | — | No | Admin account on the targets, as `domain\user` or `user@domain`. |
| `AdminPassword` | — | string | — | — | No | Password of that account. Pass it as a secret variable. |
| `WinRMProtocol` | — | pickList | — | `Http`, `Https` | No | WinRM transport to the targets. |
| `TestCertificate` | — | boolean | `true` | — | No. Shown when `WinRMProtocol` = `Https` | Skip the trust check of the target's HTTPS certificate. |
| `WebDeployPackage` | — | filePath | — | — | Yes | Web Deploy zip package, as seen from the targets. |
| `WebDeployParamFile` | — | filePath | — | — | No | Parameters file applied to the package, as seen from the targets. |
| `OverRideParams` | — | multiLine | — | — | No | Parameter values that win over the parameters file, one `name=value` per line. |
| `CreateWebSite` | — | boolean | `false` | — | No | Create the site, or update it when it exists, before the package is deployed. |
| `WebSiteName` | — | string | — | — | When `CreateWebSite` = `true` | Site to create or update. |
| `WebSitePhysicalPath` | — | filePath | `%SystemDrive%\inetpub\wwwroot` | — | When `CreateWebSite` = `true` | Folder that the site serves. |
| `WebSitePhysicalPathAuth` | — | pickList | `WebSiteUserPassThrough` | `WebSiteUserPassThrough`, `WebSiteWindowsAuth` | When `CreateWebSite` = `true` | How IIS reaches the site folder: pass-through or a named Windows account. |
| `WebSiteAuthUserName` | — | string | — | — | When `WebSitePhysicalPathAuth` = `WebSiteWindowsAuth` | Windows account for the site folder. |
| `WebSiteAuthUserPassword` | — | string | — | — | No. Shown when `WebSitePhysicalPathAuth` = `WebSiteWindowsAuth` | Password of that account. Pass it as a secret variable. |
| `AddBinding` | — | boolean | `true` | — | No. Shown when `CreateWebSite` = `true` | Add a binding to the site. |
| `AssignDuplicateBinding` | — | boolean | `false` | — | No. Shown when `AddBinding` = `true` | Add the binding even when another site already uses it. |
| `Protocol` | — | pickList | `http` | `https`, `http` | When `AddBinding` = `true` | Binding protocol. |
| `IPAddress` | — | string | `All Unassigned` | — | When `AddBinding` = `true` | Binding IP address. `All Unassigned` listens on every address. |
| `Port` | — | string | `80` | — | When `AddBinding` = `true` | Binding port. |
| `ServerNameIndication` | — | boolean | `false` | — | No. Shown when `Protocol` = `https` | Require SNI for the HTTPS binding. |
| `HostNameWithOutSNI` | — | string | — | — | No. Shown when `ServerNameIndication` = `false` | Host name of an HTTPS binding without SNI. |
| `HostNameWithHttp` | — | string | — | — | No. Shown when `Protocol` = `http` | Host name of an HTTP binding. |
| `HostNameWithSNI` | — | string | — | — | When `ServerNameIndication` = `true` | Host name of an HTTPS binding with SNI. |
| `SSLCertThumbPrint` | — | string | — | — | When `Protocol` = `https` | Thumbprint of a certificate already installed on the targets. |
| `CreateAppPool` | — | boolean | `false` | — | No | Create the app pool, or update it when it exists. |
| `AppPoolName` | — | string | — | — | When `CreateAppPool` = `true` | App pool name. |
| `DotNetVersion` | — | pickList | `v4.0` | `v4.0`, `v2.0`, `No Managed Code` | When `CreateAppPool` = `true` | CLR version of the app pool. `No Managed Code` runs no CLR. |
| `PipeLineMode` | — | pickList | `Integrated` | `Integrated`, `Classic` | When `CreateAppPool` = `true` | Managed pipeline mode of the app pool. |
| `AppPoolIdentity` | — | pickList | `ApplicationPoolIdentity` | `ApplicationPoolIdentity`, `LocalService`, `LocalSystem`, `NetworkService`, `SpecificUser` | When `CreateAppPool` = `true` | Account that the app pool runs as. |
| `AppPoolUsername` | — | string | — | — | When `AppPoolIdentity` = `SpecificUser` | User name for the `SpecificUser` identity. |
| `AppPoolPassword` | — | string | — | — | No. Shown when `AppPoolIdentity` = `SpecificUser` | Password for the `SpecificUser` identity. Pass it as a secret variable. |
| `AppCmdCommands` | — | multiLine | — | — | No | Extra `appcmd.exe` command lines, one per line. |
| `DeployInParallel` | — | boolean | `true` | — | No | Deploy to all targets at once. Otherwise one target at a time. |
| `ResourceFilteringMethod` | — | pickList | `machineNames` | `machineNames`, `tags` | No | Whether `MachineFilter` lists machine names or tags. |
| `MachineFilter` | — | string | — | — | No | Subset of the targets to deploy to: names or tags, comma-separated. Empty means all of them. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline when `allowRemoteLoginTasks` is off.
2. Pick the targets from `EnvironmentName`, narrowed by `MachineFilter` when it is set.
3. Open a WinRM session to each target with `AdminUserName` and `AdminPassword`, over
   `WinRMProtocol`. With `TestCertificate: true`, the HTTPS certificate is not checked.
4. On each target, in parallel when `DeployInParallel: true`:
   - with `CreateAppPool: true`, create or update the app pool;
   - with `CreateWebSite: true`, create or update the site and, with `AddBinding: true`, its
     binding;
   - deploy `WebDeployPackage` with Web Deploy, applying `WebDeployParamFile` and then
     `OverRideParams`;
   - run each line of `AppCmdCommands`.
5. The task fails when any target fails. Passwords are masked in the log.

## Examples

```yaml
steps:
  - task: IISRemoteDeploy@1
    inputs:
      EnvironmentName: web01.example.internal,web02.example.internal
      AdminUserName: EXAMPLE\deploy
      AdminPassword: $(DeployPassword)
      WinRMProtocol: Https
      WebDeployPackage: D:\drops\$(Build.BuildNumber)\Orders.zip
      CreateWebSite: true
      WebSiteName: Orders
      WebSitePhysicalPath: D:\sites\Orders
      Protocol: http
      Port: '80'
```

## Migrating

See [task-map](../migration/task-map.md).
