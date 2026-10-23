# SqlDacpacDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Deploys a DACPAC to a SQL Server database with `SqlPackage`, or runs a SQL file or inline SQL
with `Invoke-Sqlcmd`. It runs on an agent that is on the database server or can reach it,
usually in a deployment job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. Linux agents with `SqlPackage` and `pwsh`: TBD. |
| Requirements | `SqlPackage` for `dacpac`. The `SqlServer` PowerShell module for `sqlQuery` and `sqlInline`. Capability names: TBD. |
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
| `PublishProfile` | — | filePath | — | — | No. Shown when `TaskType` = `dacpac` | Publish profile XML with deployment options. |
| `AdditionalArguments` | — | string | — | — | No. Shown when `TaskType` = `dacpac` | Extra `SqlPackage` arguments, such as `/p:BlockOnPossibleDataLoss=true`. |
| `AdditionalArgumentsSql` | — | string | — | — | No. Shown when `TaskType` = `sqlQuery` or `TaskType` = `sqlInline` | Extra `Invoke-Sqlcmd` arguments, such as `-QueryTimeout 600`. |

## Outputs

None.

## Behaviour

1. For `TaskType: dacpac`:
   - `DacpacFile` must match exactly one file.
   - The target comes from `TargetMethod`: `ServerName`, `DatabaseName` and `AuthScheme`; or
     `ConnectionString`; or `PublishProfile`.
   - Run `SqlPackage /Action:Publish` with `PublishProfile` and `AdditionalArguments`.
2. For `TaskType: sqlQuery` or `sqlInline`:
   - Run `SqlFile` or `InlineSql` with `Invoke-Sqlcmd` against `ServerName` and `DatabaseName`,
     adding `AdditionalArgumentsSql`.
   - With `ExecuteInTransaction: true`, wrap the script in one transaction that is rolled back
     on error. With `ExclusiveLock: true`, hold the application lock `AppLockName` while it
     runs.
3. With `AuthScheme: windowsAuthentication`, the agent's service account logs in. Otherwise
   `SqlUsername` and `SqlPassword` are used, and the password is masked in the log.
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
