# CloudMySqlDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Runs a MySQL script, from a file or inline, against a managed MySQL server in the cloud. It opens the server firewall for the agent first, and can close it again afterwards.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The `mysql` client on the agent. Exact demand: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection that can change the server's firewall. |
| `ServerName` | — | `string` | — | — | Yes | Host name of the managed MySQL server, such as `mydb.mysql.example.com`. |
| `DatabaseName` | — | `string` | — | — | No | Database to use. It is created when missing. When empty, the script must name the database. |
| `SqlUsername` | — | `string` | — | — | Yes | Admin login of the server. |
| `SqlPassword` | — | `string` | — | — | Yes | Password of that login. Use a secret variable. |
| `TaskNameSelector` | — | `pickList` | `SqlTaskFile` | `SqlTaskFile`, `InlineSqlTask` | No | Run a script file (`SqlTaskFile`) or an inline script (`InlineSqlTask`). |
| `SqlFile` | — | `filePath` | — | — | Yes. Shown when `TaskNameSelector` = `SqlTaskFile` | Path to the `.sql` file, on the agent or on a share it can read. |
| `SqlInline` | — | `multiLine` | — | — | Yes. Shown when `TaskNameSelector` = `InlineSqlTask` | MySQL statements to run. |
| `SqlAdditionalArguments` | — | `string` | — | — | No | Extra options for the `mysql` client. |
| `IpDetectionMethod` | — | `pickList` | `AutoDetect` | `AutoDetect`, `IPAddressRange` | Yes | Open the server firewall for the agent's own IP address (`AutoDetect`), or for a range you give. |
| `StartIpAddress` | — | `string` | — | — | Yes. Shown when `IpDetectionMethod` = `IPAddressRange` | First address of the range, such as `198.51.100.10`. |
| `EndIpAddress` | — | `string` | — | — | Yes. Shown when `IpDetectionMethod` = `IPAddressRange` | Last address of the range, such as `198.51.100.20`. |
| `DeleteFirewallRule` | — | `boolean` | `true` | — | No | Remove the firewall rule when the task ends. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Add a firewall rule on the server for the agent's IP address, or for `StartIpAddress` to `EndIpAddress`.
3. Create `DatabaseName` when it does not exist.
4. Run `SqlFile` or `SqlInline` with the `mysql` client, adding `SqlAdditionalArguments`. A client error fails the task.
5. With `DeleteFirewallRule: true`, remove the rule, whether the script passed or failed.

## Examples

Run a migration script:

```yaml
steps:
  - task: CloudMySqlDeploy@1
    inputs:
      cloudConnection: prod-cloud
      ServerName: contoso-db.mysql.example.com
      DatabaseName: orders
      SqlUsername: dbadmin
      SqlPassword: $(MySqlPassword)
      TaskNameSelector: SqlTaskFile
      SqlFile: $(Pipeline.Workspace)/db/migrate.sql
      IpDetectionMethod: AutoDetect
      DeleteFirewallRule: true
```

## Migrating

See [task-map](../migration/task-map.md).
