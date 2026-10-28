# MySqlScriptRun@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs a MySQL script file or inline SQL against a MySQL server with the `mysql` client on the
agent. It is meant for a deployment job on the database host or on a machine that can reach it.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | The `mysql` command-line client on the step's `PATH`. Without it, the task fails. The agent reports no capability for it, so the task adds no automatic demand. |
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
   `SqlAdditionalArguments`. The command is
   `mysql --defaults-extra-file=<file> -h <ServerName> -u <SqlUsername> [-D <DatabaseName>] <SqlAdditionalArguments> -e "source <script>"`.
   `SqlInline` is written to a temporary `.sql` file in `Agent.TempDirectory` first, and the
   script path is given with forward slashes, which the client also reads on Windows.
2. The password reaches the client in a temporary option file (`[client]` `password=`) in
   `Agent.TempDirectory`, readable by the agent's user only, given with
   `--defaults-extra-file` and deleted when the client ends. It never appears on the command
   line, and the masker hides it in the log. `MYSQL_PWD` is not used: the client deprecates it.
3. A non-zero exit code from the client fails the task. With `-e`, the client stops at the
   first statement that fails.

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
