# CloudSqlDacpacDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys a DACPAC to a managed SQL database in the cloud with `sqlpackage`, or runs SQL from a file or inline. It can also extract, export, import or report on a database. It opens the server firewall for the agent first.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only, as at the source. Linux support: TBD. |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | `sqlpackage` on the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnectionType` | `ConnectedServiceNameSelector` | `pickList` | `cloudConnection` | `ConnectedServiceName`, `cloudConnection` | No | Kind of cloud connection: classic (`ConnectedServiceName`) or resource manager (`cloudConnection`). |
| `cloudClassicConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes. Shown when `cloudConnectionType` = `ConnectedServiceName` | Cloud connection of the classic kind. |
| `cloudConnection` | — | `connection:cloud` | — | — | Yes. Shown when `cloudConnectionType` = `cloudConnection` | Cloud connection of the resource manager kind. |
| `AuthenticationType` | — | `pickList` | `server` | `server`, `directoryAuthenticationPassword`, `directoryAuthenticationIntegrated`, `connectionString`, `servicePrincipal` | Yes | How to sign in to the database: SQL login, directory password, directory integrated, a connection string, or the connection's service principal. |
| `ServerName` | — | `string` | — | — | Yes. Shown when `AuthenticationType` = `server` or `AuthenticationType` = `directoryAuthenticationPassword` or `AuthenticationType` = `directoryAuthenticationIntegrated` or `AuthenticationType` = `servicePrincipal` | Server name, with an optional port, such as `contoso.database.example.com,1433`. |
| `DatabaseName` | — | `string` | — | — | Yes. Shown when `AuthenticationType` = `server` or `AuthenticationType` = `directoryAuthenticationPassword` or `AuthenticationType` = `directoryAuthenticationIntegrated` or `AuthenticationType` = `servicePrincipal` | Database to deploy to. |
| `SqlUsername` | — | `string` | — | — | Yes. Shown when `AuthenticationType` = `server` | SQL admin login. |
| `SqlPassword` | — | `string` | — | — | Yes. Shown when `AuthenticationType` = `server` | Password of the SQL login. Use a secret variable. |
| `directorySqlUsername` | — | `string` | — | — | Yes. Shown when `AuthenticationType` = `directoryAuthenticationPassword` | Directory user name. |
| `directorySqlPassword` | — | `string` | — | — | Yes. Shown when `AuthenticationType` = `directoryAuthenticationPassword` | Password of the directory user. Use a secret variable. |
| `ConnectionString` | — | `multiLine` | — | — | Yes. Shown when `AuthenticationType` = `connectionString` | Full connection string. Keep the password in a secret variable. |
| `deployType` | `TaskNameSelector` | `pickList` | `DacpacTask` | `DacpacTask`, `SqlTask`, `InlineSqlTask` | Yes | Deploy with a DACPAC, run a SQL file, or run inline SQL. |
| `DeploymentAction` | — | `pickList` | `Publish` | `Publish`, `Extract`, `Export`, `Import`, `Script`, `DriftReport`, `DeployReport` | Yes. Shown when `deployType` = `DacpacTask` | `sqlpackage` action to run. |
| `DacpacFile` | — | `filePath` | — | — | Yes. Shown when `DeploymentAction` = `Publish` or `DeploymentAction` = `Script` or `DeploymentAction` = `DeployReport` | Path to the `.dacpac` file, on the agent or on a share it can read. |
| `BacpacFile` | — | `filePath` | — | — | Yes. Shown when `DeploymentAction` = `Import` | Path to the `.bacpac` file to import. |
| `SqlFile` | — | `filePath` | — | — | Yes. Shown when `deployType` = `SqlTask` | Path to the `.sql` file. |
| `SqlInline` | — | `multiLine` | — | — | Yes. Shown when `deployType` = `InlineSqlTask` | SQL statements to run. |
| `PublishProfile` | — | `filePath` | — | — | No. Shown when `deployType` = `DacpacTask` or `DeploymentAction` = `Script` or `DeploymentAction` = `DeployReport` | Path to a publish profile XML file that fine-tunes the deployment. |
| `AdditionalArguments` | — | `string` | — | — | No. Shown when `deployType` = `DacpacTask` or `DeploymentAction` = `Extract` or `DeploymentAction` = `Export` or `DeploymentAction` = `Import` or `DeploymentAction` = `Script` or `DeploymentAction` = `DeployReport` or `DeploymentAction` = `DriftReport` | Extra `sqlpackage` arguments, such as `/p:IgnoreAnsiNulls=True`. |
| `SqlAdditionalArguments` | — | `string` | — | — | No. Shown when `deployType` = `SqlTask` | Extra `Invoke-Sqlcmd` arguments for a SQL file. |
| `InlineAdditionalArguments` | — | `string` | — | — | No. Shown when `deployType` = `InlineSqlTask` | Extra `Invoke-Sqlcmd` arguments for inline SQL. |
| `IpDetectionMethod` | — | `pickList` | `AutoDetect` | `AutoDetect`, `IPAddressRange` | Yes | Open the server firewall for the agent's own IP address (`AutoDetect`), or for a range you give. |
| `StartIpAddress` | — | `string` | — | — | Yes. Shown when `IpDetectionMethod` = `IPAddressRange` | First address of the range, such as `198.51.100.10`. |
| `EndIpAddress` | — | `string` | — | — | Yes. Shown when `IpDetectionMethod` = `IPAddressRange` | Last address of the range, such as `198.51.100.20`. |
| `DeleteFirewallRule` | — | `boolean` | `true` | — | No | Remove the firewall rule when the task ends. |

## Outputs

| Output | Description |
|---|---|
| `SqlDeploymentOutputFile` | Path of the file that `Extract`, `Export`, `Script`, `DriftReport` or `DeployReport` produced. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Add a firewall rule on the server for the agent's IP address, or for `StartIpAddress` to `EndIpAddress`.
3. Sign in to the database with `AuthenticationType`.
4. Run the chosen work: `sqlpackage` with `DeploymentAction`, `PublishProfile` and `AdditionalArguments`; or `Invoke-Sqlcmd` with `SqlFile` or `SqlInline`. A non-zero exit fails the task.
5. For an action that writes a file, set `SqlDeploymentOutputFile`.
6. With `DeleteFirewallRule: true`, remove the rule, whether the script passed or failed.

## Examples

Publish a DACPAC with a SQL login:

```yaml
steps:
  - task: CloudSqlDacpacDeploy@1
    name: db
    inputs:
      cloudConnection: prod-cloud
      AuthenticationType: server
      ServerName: contoso.database.example.com
      DatabaseName: Orders
      SqlUsername: dbadmin
      SqlPassword: $(SqlPassword)
      deployType: DacpacTask
      DeploymentAction: Publish
      DacpacFile: $(Pipeline.Workspace)/db/Orders.dacpac
      AdditionalArguments: /p:BlockOnPossibleDataLoss=true
```

Produce a deploy report only:

```yaml
steps:
  - task: CloudSqlDacpacDeploy@1
    name: report
    inputs:
      cloudConnection: prod-cloud
      AuthenticationType: servicePrincipal
      ServerName: contoso.database.example.com
      DatabaseName: Orders
      deployType: DacpacTask
      DeploymentAction: DeployReport
      DacpacFile: $(Pipeline.Workspace)/db/Orders.dacpac
  - script: echo "Report at $(report.SqlDeploymentOutputFile)"
```

## Migrating

See [task-map](../migration/task-map.md).
