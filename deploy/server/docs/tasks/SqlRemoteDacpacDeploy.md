# SqlRemoteDacpacDeploy@1

> Status: implemented after v1, in batch Gated ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)). The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. Prefer a deployment job that runs on the target's own agent.

> Its source is deprecated, and this task is kept for completeness. Use `SqlDacpacDeploy@1` in a deployment job instead.

## Purpose

Deploys a DACPAC to SQL Server through a list of remote Windows machines. It opens a WinRM
session to each one and runs `SqlPackage` there.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents only, with Windows PowerShell 5.1. Other agents fail the task. The targets run WinRM and have `SqlPackage`. |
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
| `Protocol` | — | pickList | — | `Http`, `Https` | No | WinRM transport to the targets. Empty means `Http`. |
| `TestCertificate` | — | boolean | `false` | — | No. Shown when `Protocol` = `Https` | Skip the trust check of the target's HTTPS certificate. |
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
   `REMOTE_TASK_PASSWORD`, and `SqlPassword` and a `ConnectionString` as
   `REMOTE_TASK_SECRET_<n>`, handed to each session as script block arguments. They are never in
   the script file or on the agent's command lines, and the masker hides them in the log.
4. The script opens a WinRM session to each target with `New-PSSession`, with `AdminUserName`
   and the password turned into a credential by `ConvertTo-SecureString`, over `Protocol`
   (`-UseSSL` for `Https`; the port of a `host:port` entry, otherwise 5986 for HTTPS and 5985 for
   HTTP). With `Https` the session validates the certificate unless `TestCertificate: true`, which
   skips the CA, name and revocation checks and gets the step a warning. All sessions open before any target changes, so a machine that
   cannot be reached fails the task before anything is deployed.
5. On each target, through `Invoke-Command`, it finds `SqlPackage.exe` on the target's `PATH`,
   else the newest in `%ProgramFiles%\Microsoft SQL Server\<n>\DAC\bin` (also under
   `%ProgramFiles(x86)%`), and runs `SqlPackage /Action:Publish /SourceFile:<DacpacFile>` with:
   - for `server`, `/TargetServerName:<ServerName> /TargetDatabaseName:<DatabaseName>`, and with
     a `SqlUsername`, `/TargetUser:<SqlUsername> /TargetPassword:<SqlPassword>`; an empty
     `SqlUsername` is Windows authentication as the session's account;
   - for `connectionString`, `/TargetConnectionString:<ConnectionString>`; the whole connection
     string is treated as a secret;
   - for `publishProfile`, only the profile;
   - `/Profile:<PublishProfile>` when it is set, then the words of `AdditionalArguments`.

   The `.dacpac` and the profile are not copied: their paths are read on the target. On the
   target, `SqlPackage` gets the SQL password or connection string on its command line
   ([TD-208](../tech-debt.md#register)).
6. With `DeployInParallel: true`, the targets run at the same time; otherwise one after another,
   and the first target that fails stops the task before the next one starts. Each line of a
   target's output is prefixed with `[<machine>]` in the log.
7. A tool that exits with a non-zero code fails that target. The task fails when any target
   fails, and the log ends with the failed machines' names. The sessions are closed at the end.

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
