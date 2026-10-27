# MySqlScriptRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. In the backlog.

## Purpose

Runs a MySQL script file or inline SQL against a MySQL server with the `mysql` client on the
agent. It is meant for a deployment job on the database host or on a machine that can reach it.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | The `mysql` command-line client on the agent. Capability name: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `TaskNameSelector` | — | pickList | `SqlTaskFile` | `SqlTaskFile`, `InlineSqlTask` | No | Where the SQL comes from: a script file (`SqlTaskFile`) or inline text (`InlineSqlTask`). |
| `SqlFile` | — | filePath | — | — | When `TaskNameSelector` = `SqlTaskFile` | Path of the `.sql` file to run. |
| `SqlInline` | — | multiLine | — | — | When `TaskNameSelector` = `InlineSqlTask` | SQL statements to run. |
| `ServerName` | — | string | `localhost` | — | Yes | Host name of the MySQL server, as seen from the agent. |
| `DatabaseName` | — | string | — | — | No | Database to run against. When empty, the script must create or select its own database. |
| `SqlUsername` | — | string | — | — | Yes | MySQL account to log in with. |
| `SqlPassword` | — | string | — | — | Yes | Password of that account. Pass it as a secret variable. |
| `SqlAdditionalArguments` | — | string | — | — | No | Extra options for the `mysql` client, such as `--connect-timeout=10`. |

## Outputs

None.

## Behaviour

1. Run the SQL from `SqlFile` or `SqlInline` with the `mysql` client, connecting to
   `ServerName` as `SqlUsername`, against `DatabaseName` when it is set, with
   `SqlAdditionalArguments`.
2. The password reaches the client without appearing on the command line or in the log (TBD:
   option file or environment variable).
3. A non-zero exit code from the client fails the task.

## Examples

```yaml
steps:
  - task: MySqlScriptRun@1
    inputs:
      TaskNameSelector: SqlTaskFile
      SqlFile: $(Pipeline.Workspace)/db/migrate.sql
      ServerName: localhost
      DatabaseName: orders
      SqlUsername: deploy
      SqlPassword: $(MySqlDeployPassword)
```

## Migrating

See [task-map](../migration/task-map.md).
