# CloudServiceDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys a packaged cloud service, made of roles described by a service definition and a service configuration, to the provider's classic cloud-service hosting.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only, as at the source. Linux support: TBD. |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The cloud provider's PowerShell module on the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection for the deployment. |
| `ResourceGroupName` | — | `string` | — | — | Yes | Resource group of the cloud service. |
| `cloudStorageAccount` | — | `string` | — | — | Yes | Existing storage account that stages the package. |
| `ServiceName` | — | `string` | — | — | Yes | Name of the cloud service. |
| `ServiceLocation` | — | `string` | — | — | Yes | Region for a new cloud service. |
| `CsCfg` | — | `filePath` | — | — | Yes | Path to the service configuration file (`.cscfg`). |
| `CsDef` | — | `filePath` | — | — | Yes | Path to the service definition file (`.csdef`). |
| `CsPkg` | — | `filePath` | — | — | Yes | Path to the service package (`.cspkg`). |
| `SecretVault` | — | `string` | — | — | No | Secret vault that holds the service's certificates. |
| `DeploymentLabel` | — | `string` | `$(Build.BuildNumber)` | — | No | Label of the new deployment. |
| `AppendDateTimeToLabel` | — | `boolean` | `false` | — | No | Add the current date and time to the label. |
| `UpgradeMode` | — | `string` | `Auto` | — | No | How role instances update: `Auto`, `Manual` or `Simultaneous`. |
| `AllowUpgrade` | — | `boolean` | `true` | — | No | Upgrade an existing deployment in place. |
| `VerifyRoleInstanceStatus` | — | `boolean` | `false` | — | No | Wait until every role instance is ready. |
| `DiagnosticStorageAccountKeys` | — | `multiLine` | — | — | No | Storage keys for each role's diagnostics account, one `Role:StorageKey` per line. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Upload `CsPkg` to `cloudStorageAccount`.
3. Create the cloud service in `ServiceLocation` when it does not exist. Load certificates from `SecretVault` when set.
4. Create or upgrade the deployment with `CsCfg` and `CsDef`, labelled `DeploymentLabel`, using `UpgradeMode`.
5. Set up diagnostics with `DiagnosticStorageAccountKeys`.
6. With `VerifyRoleInstanceStatus`, wait for every role instance to be ready. A role that never gets ready fails the task.

## Examples

Deploy a cloud service package:

```yaml
steps:
  - task: CloudServiceDeploy@1
    inputs:
      cloudConnection: prod-cloud
      ResourceGroupName: rg-legacy-svc
      cloudStorageAccount: contosostaging
      ServiceName: contoso-worker
      ServiceLocation: West Europe
      CsPkg: $(Pipeline.Workspace)/drop/Worker.cspkg
      CsCfg: $(Pipeline.Workspace)/drop/ServiceConfiguration.Cloud.cscfg
      CsDef: $(Pipeline.Workspace)/drop/ServiceDefinition.csdef
      VerifyRoleInstanceStatus: true
```

## Migrating

See [task-map](../migration/task-map.md).
