# SqlRemoteDacpacDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `allowRemoteLoginTasks`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin enables `allowRemoteLoginTasks`. Prefer a deployment job that runs on the target's own agent.

> Its source is deprecated, and this task is kept for completeness. Use `SqlDacpacDeploy@1` in a deployment job instead.

## Purpose

Deploys a DACPAC to SQL Server through a list of remote Windows machines. It opens a WinRM
session to each one and runs `SqlPackage` there.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. The targets run WinRM and have `SqlPackage`. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `allowRemoteLoginTasks` must be on. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `EnvironmentName` | — | string | — | — | Yes | Target machines, comma-separated, as `host` or `host:port`. A variable that holds the list also works. |
| `AdminUserName` | — | string | — | — | No | Admin account on the targets, as `domain\user` or `user@domain`. |
| `AdminPassword` | — | string | — | — | No | Password of that account. Pass it as a secret variable. |
| `Protocol` | — | pickList | — | `Http`, `Https` | No | WinRM transport to the targets. |
| `TestCertificate` | — | boolean | `true` | — | No. Shown when `Protocol` = `Https` | Skip the trust check of the target's HTTPS certificate. |
| `DacpacFile` | — | filePath | — | — | Yes | Path of the `.dacpac` file, as seen from the targets. |
| `TargetMethod` | — | pickList | `server` | `server`, `connectionString`, `publishProfile` | Yes | How the target database is given: by `server` and database name, a `connectionString`, or a `publishProfile`. |
| `ServerName` | — | string | `localhost` | — | When `TargetMethod` = `server` | SQL Server instance, such as `localhost` or `host\instance`. |
| `DatabaseName` | — | string | — | — | When `TargetMethod` = `server` | Target database. |
| `SqlUsername` | — | string | — | — | No. Shown when `TargetMethod` = `server` | SQL Server login. Empty means Windows authentication. |
| `SqlPassword` | — | string | — | — | No. Shown when `TargetMethod` = `server` | Password of that login. Pass it as a secret variable. |
| `ConnectionString` | — | string | — | — | When `TargetMethod` = `connectionString` | Full connection string for the target database. |
| `PublishProfile` | — | filePath | — | — | No | Publish profile XML with deployment options, as seen from the targets. |
| `AdditionalArguments` | — | string | — | — | No | Extra `SqlPackage` arguments. |
| `DeployInParallel` | — | boolean | `true` | — | No | Deploy to all targets at once. Otherwise one target at a time. |
| `ResourceFilteringMethod` | — | pickList | `machineNames` | `machineNames`, `tags` | No | Whether `MachineFilter` lists machine names or tags. |
| `MachineFilter` | — | string | — | — | No | Subset of the targets to deploy to: names or tags, comma-separated. Empty means all of them. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline when `allowRemoteLoginTasks` is off.
2. Pick the targets from `EnvironmentName`, narrowed by `MachineFilter` when it is set.
3. Open a WinRM session to each target with `AdminUserName` and `AdminPassword`, over
   `Protocol`. With `TestCertificate: true`, the HTTPS certificate is not checked.
4. On each target, run `SqlPackage /Action:Publish` for `DacpacFile` against the database that
   `TargetMethod` describes, adding `PublishProfile` and `AdditionalArguments`. Targets run at
   the same time with `DeployInParallel: true`.
5. The task fails when any target fails. Passwords are masked in the log.

## Examples

```yaml
steps:
  - task: SqlRemoteDacpacDeploy@1
    inputs:
      EnvironmentName: sql01.example.internal
      AdminUserName: EXAMPLE\deploy
      AdminPassword: $(DeployPassword)
      Protocol: Https
      DacpacFile: D:\drops\$(Build.BuildNumber)\Orders.Database.dacpac
      TargetMethod: server
      ServerName: localhost
      DatabaseName: Orders
```

## Migrating

See [task-map](../migration/task-map.md).
