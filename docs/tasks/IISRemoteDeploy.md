# IISRemoteDeploy@1

> Status: implemented after v1, in batch Gated ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)). The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. Prefer a deployment job that runs on the target's own agent.

> Its source is deprecated, and this task is kept for completeness. Use `IISSiteDeploy@1` and `IISSiteManage@1` in a deployment job instead.

## Purpose

Deploys a Web Deploy package to IIS on a list of remote Windows machines over WinRM. It can
create or update the site, its binding and its app pool on each machine first.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents only, with Windows PowerShell 5.1. Other agents fail the task. The targets run WinRM, IIS and Web Deploy 3 (`msdeploy.exe`). |
| Requirements | The agent can open WinRM sessions to the targets: HTTPS listeners on the targets, or the targets in the agent's `TrustedHosts` for HTTP outside a domain. The task changes no WinRM setting. |
| Automatic demands | `Agent.OS -equals Windows`. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `EnvironmentName` | — | string | — | — | Yes | Target machines, comma-separated or one per line, as `host` or `host:port`. A variable that holds the list also works. |
| `AdminUserName` | — | string | — | — | No | Admin account on the targets, as `domain\user` or `user@domain`. Empty means the agent's own account. |
| `AdminPassword` | — | string | — | — | No | Password of that account. Pass it as a secret variable. |
| `WinRMProtocol` | — | pickList | — | `Http`, `Https` | No | WinRM transport to the targets. Empty means `Http`. |
| `TestCertificate` | — | boolean | `false` | — | No. Shown when `WinRMProtocol` = `Https` | Skip the trust check of the target's HTTPS certificate. |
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
| `ResourceFilteringMethod` | — | pickList | `machineNames` | `machineNames`, `tags` | No | Whether `MachineFilter` lists machine names or tags. `tags` is a compile error: the machines of `EnvironmentName` are a plain list with no tags ([TD-206](../tech-debt.md#register)). |
| `MachineFilter` | — | string | — | — | No | Subset of the targets to deploy to: machine names, comma-separated, matched without case against the `host:port` entry or its host. Empty means all of them. A filter that matches none fails the task. |

## Outputs

None.

## Behaviour

1. The compiler rejects the pipeline unless `MZ_ALLOW_REMOTE_LOGIN_TASKS` is `true`, and the
   scheduler checks the setting again when the job starts. On an agent that is not Windows, the
   task fails.
2. Pick the targets from `EnvironmentName`, narrowed by `MachineFilter` when it is set.
3. The agent writes one Windows PowerShell script into `$(Agent.TempDirectory)` and runs it with
   `powershell.exe`. `AdminPassword` reaches that process only as the environment variable
   `REMOTE_TASK_PASSWORD`, and `AppPoolPassword` and `WebSiteAuthUserPassword` as
   `REMOTE_TASK_SECRET_<n>`, handed to each session as script block arguments. They are never in
   the script file or on the agent's command lines, and the masker hides them in the log.
4. The script opens a WinRM session to each target with `New-PSSession`, with `AdminUserName`
   and the password turned into a credential by `ConvertTo-SecureString`, over `WinRMProtocol`
   (`-UseSSL` for `Https`; the port of a `host:port` entry, otherwise 5986 for HTTPS and 5985 for
   HTTP). With `Https` the session validates the certificate unless `TestCertificate: true`, which
   skips the CA, name and revocation checks and gets the step a warning. All sessions open before any target changes, so a machine that
   cannot be reached fails the task before anything is deployed.
5. On each target, through `Invoke-Command`, with `appcmd.exe` from `%windir%\system32\inetsrv`:
   - with `CreateAppPool: true`, create the app pool, or update the settings the step gives on
     an existing one, as [`IISSiteManage@1`](IISSiteManage.md) does;
   - with `CreateWebSite: true`, create the site with its folder, folder account and binding, or
     update the folder and folder account of an existing one, as `IISSiteManage@1` does. With
     `AddBinding: true`, the binding is built from `Protocol`, `IPAddress`, `Port`, the host name
     input for the protocol and SNI, and `SSLCertThumbPrint` (bound with `netsh http add
     sslcert`). On an existing site it is added when the site lacks it, and the site's other
     bindings stay. With `AssignDuplicateBinding: false`, a binding that another site already
     has fails the target. With `CreateAppPool: true` too, the site runs in that app pool;
   - deploy `WebDeployPackage` with `msdeploy.exe -verb:sync -source:package="<package>"
     -dest:auto`, adding `-setParamFile:"<WebDeployParamFile>"`, then, with `CreateWebSite: true`,
     `-setParam:name="IIS Web Application Name",value="<WebSiteName>"`, then a `-setParam` for
     each `name=value` line of `OverRideParams`, with the quotes around a name or value dropped,
     so `"IIS Web Application Name"="Fabrikam"` works too. `msdeploy.exe` is found through the Web Deploy 3
     registry key, else in `%ProgramFiles%\IIS\Microsoft Web Deploy V3`. The package and the
     parameters file are not copied: their paths are read on the target;
   - run each line of `AppCmdCommands` with `appcmd.exe`.

   On the target, `appcmd.exe` gets the app pool and folder passwords on its command line
   ([TD-208](../tech-debt.md#register)).
6. With `DeployInParallel: true`, the targets run at the same time; otherwise one after another,
   and the first target that fails stops the task before the next one starts. Each line of a
   target's output is prefixed with `[<machine>]` in the log.
7. A tool that exits with a non-zero code fails that target. The task fails when any target
   fails, and the log ends with the failed machines' names. The sessions are closed at the end.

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
