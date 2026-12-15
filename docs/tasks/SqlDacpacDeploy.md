# SqlDacpacDeploy@1

> Status: implemented after v1, in the sixth Tier 2 batch (ADR 0028).

> Tier: T2. Implemented after the v1 core.

## Purpose

Deploys a DACPAC to a SQL Server database with `SqlPackage`, or runs a SQL file or inline SQL
with `Invoke-Sqlcmd`. It runs on an agent that is on the database server or can reach it,
usually in a deployment job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows and Linux agents. On Linux, `dacpac` needs `sqlpackage` on the `PATH`, and `sqlQuery` and `sqlInline` need `pwsh` with the `SqlServer` module; `windowsAuthentication` works on Windows only. |
| Requirements | `SqlPackage` for `dacpac`. The `SqlServer` PowerShell module for `sqlQuery` and `sqlInline`: Windows PowerShell (`powershell.exe`) on Windows, `pwsh` elsewhere. |
| Automatic demands | None, because the two modes need different tools. The agent reports the `sqlpackage` capability, so a job that deploys a DACPAC can add `demands: [sqlpackage]`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `TaskType` | — | pickList | `dacpac` | `dacpac`, `sqlQuery`, `sqlInline` | Yes | What to run: a `dacpac`, a `.sql` file (`sqlQuery`), or inline SQL (`sqlInline`). |
| `DacpacFile` | — | filePath | — | — | When `TaskType` = `dacpac` | Path of the `.dacpac` file. Wildcards are allowed, and the pattern must match one file. |
| `SqlFile` | — | filePath | — | — | When `TaskType` = `sqlQuery` | Path of the `.sql` file. |
| `ExecuteInTransaction` | — | boolean | `false` | — | No. Shown when `TaskType` = `sqlQuery` | Run the script inside one transaction, rolled back on error. |
| `ExclusiveLock` | — | boolean | `false` | — | No. Shown when `ExecuteInTransaction` = `true` | Hold an exclusive application lock while the script runs. |
| `AppLockName` | — | string | — | — | When `ExclusiveLock` = `true` | Name of that application lock. |
| `InlineSql` | — | multiLine | — | — | When `TaskType` = `sqlInline` | SQL statements to run. |
| `TargetMethod` | — | pickList | `server` | `server`, `connectionString`, `publishProfile` | When `TaskType` = `dacpac` | How the target database is given: by `server` and database name, a `connectionString`, or a `publishProfile`. |
| `ServerName` | — | string | `localhost` | — | When `TargetMethod` = `server` or `TaskType` = `sqlQuery` or `TaskType` = `sqlInline` | SQL Server instance, such as `localhost` or `host\instance`. |
| `DatabaseName` | — | string | — | — | When `TargetMethod` = `server` or `TaskType` = `sqlQuery` or `TaskType` = `sqlInline` | Target database. |
| `AuthScheme` | — | pickList | `windowsAuthentication` | `windowsAuthentication`, `sqlServerAuthentication` | When `TargetMethod` = `server` or `TaskType` = `sqlQuery` or `TaskType` = `sqlInline` | Log in with the agent's Windows identity, or with a SQL Server login. |
| `SqlUsername` | — | string | — | — | When `AuthScheme` = `sqlServerAuthentication` | SQL Server login. |
| `SqlPassword` | — | string | — | — | When `AuthScheme` = `sqlServerAuthentication` | Password of that login. Pass it as a secret variable. |
| `ConnectionString` | — | string | — | — | When `TargetMethod` = `connectionString` | Full connection string for the target database. |
| `PublishProfile` | — | filePath | — | — | When `TargetMethod` = `publishProfile`. Shown when `TaskType` = `dacpac` | Publish profile XML with deployment options. |
| `AdditionalArguments` | — | string | — | — | No. Shown when `TaskType` = `dacpac` | Extra `SqlPackage` arguments, such as `/p:BlockOnPossibleDataLoss=true`. |
| `AdditionalArgumentsSql` | — | string | — | — | No. Shown when `TaskType` = `sqlQuery` or `TaskType` = `sqlInline` | Extra `Invoke-Sqlcmd` arguments, such as `-QueryTimeout 600`. |

## Outputs

None.

## Behaviour

1. For `TaskType: dacpac`:
   - `DacpacFile` must match exactly one file, under `$(System.DefaultWorkingDirectory)` when
     relative.
   - SqlPackage is `sqlpackage` on the step's `PATH`, else the `SqlPackage.exe` of the newest
     `%ProgramFiles%\Microsoft SQL Server\<nnn>\DAC\bin` folder
     (TD-153). When neither exists, the task fails.
   - The target comes from `TargetMethod`: the server and database, with the SQL login for
     `sqlServerAuthentication`; or the connection string; or only the profile. A SQL login or a
     connection string never goes on the command line. The task writes it to a publish profile in
     `Agent.TempDirectory`, readable by the agent's user only, and merges `PublishProfile` into it
     when that is set; the target in the task's inputs wins. The whole connection string is masked
     in the log, because it usually holds a password.
   - Run `SqlPackage /Action:Publish /SourceFile:<dacpac>` with `/TargetServerName` and
     `/TargetDatabaseName` for `windowsAuthentication`, `/Profile:` when there is a profile, and
     `AdditionalArguments` split into words at spaces.
2. For `TaskType: sqlQuery` or `sqlInline`:
   - The task copies `SqlFile` (UTF-8, or UTF-16 with a byte order mark) or `InlineSql` into a
     temporary `.sql` file and runs it with `Invoke-Sqlcmd -InputFile` against `ServerName` and
     `DatabaseName`, so `GO` batch separators work. `AdditionalArgumentsSql` is added to the
     `Invoke-Sqlcmd` call as PowerShell text, for example `-QueryTimeout 600 -TrustServerCertificate`.
     The `SqlServer` module 22 and later encrypts the connection by default, so a server without a
     trusted certificate needs `-TrustServerCertificate`.
   - With `ExecuteInTransaction: true`, the script is wrapped in `SET XACT_ABORT ON`,
     `BEGIN TRANSACTION` and `COMMIT TRANSACTION`, so the first error rolls everything back.
     With `ExclusiveLock: true` as well, `sp_getapplock` takes the exclusive lock `AppLockName`,
     owned by the transaction, before the script runs.
3. With `AuthScheme: windowsAuthentication`, the agent's service account logs in. Otherwise
   `SqlUsername` and `SqlPassword` are used, and the password is masked in the log. For
   `Invoke-Sqlcmd`, the password reaches PowerShell through an environment variable, not the
   script file.
4. A non-zero exit code or a SQL error fails the task.

## Examples

Publish a DACPAC in a deployment job on the database server:

```yaml
steps:
  - task: SqlDacpacDeploy@1
    inputs:
      TaskType: dacpac
      DacpacFile: $(Pipeline.Workspace)/drop/Orders.Database.dacpac
      TargetMethod: server
      ServerName: localhost
      DatabaseName: Orders
      AuthScheme: windowsAuthentication
      AdditionalArguments: /p:BlockOnPossibleDataLoss=true
```

Run a script inside a transaction:

```yaml
steps:
  - task: SqlDacpacDeploy@1
    inputs:
      TaskType: sqlQuery
      SqlFile: $(Pipeline.Workspace)/drop/sql/backfill.sql
      ExecuteInTransaction: true
      ServerName: localhost
      DatabaseName: Orders
      AuthScheme: sqlServerAuthentication
      SqlUsername: deploy
      SqlPassword: $(SqlDeployPassword)
```

## Migrating

See [task-map](../migration/task-map.md).
