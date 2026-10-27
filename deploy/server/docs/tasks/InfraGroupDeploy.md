# InfraGroupDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.
>
> Kept for completeness only. This task is not planned. Use `InfraTemplateDeploy@1` instead.

## Purpose

Deploys an infrastructure template to a resource group, or starts, stops, restarts or deletes the virtual machines in a group. It can also prepare those machines for later deployments.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Remote login | With `enableDeploymentPrerequisites` set, it configures software on the virtual machines. |
| Automatic demands | TBD. Set by the provider adapter (for example a cloud CLI or SDK on the agent). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection for the deployment. |
| `action` | — | `pickList` | `Create Or Update Resource Group` | `Create Or Update Resource Group`, `Select Resource Group`, `Start`, `Stop`, `StopWithDeallocate`, `Restart`, `Delete`, `DeleteRG` | Yes | What to do with the resource group or its virtual machines. |
| `resourceGroupName` | — | `string` | — | — | Yes | Resource group to act on. |
| `location` | — | `string` | — | — | Yes. Shown when `action` = `Create Or Update Resource Group` | Region for a new resource group. Ignored when the group exists. |
| `templateLocation` | — | `pickList` | `Linked artifact` | `Linked artifact`, `URL of the file` | Yes. Shown when `action` = `Create Or Update Resource Group` | Take the template from a file in the workspace (`Linked artifact`) or from a URL. |
| `csmFileLink` | — | `string` | — | — | Yes. Shown when `templateLocation` = `URL of the file` and `action` = `Create Or Update Resource Group` | URL of the template file. |
| `csmParametersFileLink` | — | `string` | — | — | No. Shown when `templateLocation` = `URL of the file` and `action` = `Create Or Update Resource Group` | URL of the parameters file. |
| `csmFile` | — | `filePath` | — | — | Yes. Shown when `templateLocation` = `Linked artifact` and `action` = `Create Or Update Resource Group` | Path or pattern of the template file in the workspace. |
| `csmParametersFile` | — | `filePath` | — | — | No. Shown when `templateLocation` = `Linked artifact` and `action` = `Create Or Update Resource Group` | Path or pattern of the parameters file in the workspace. |
| `overrideParameters` | — | `multiLine` | — | — | No. Shown when `action` = `Create Or Update Resource Group` | Template parameters to override, as `-name value` pairs. |
| `deploymentMode` | — | `pickList` | `Incremental` | `Incremental`, `Complete`, `Validation` | Yes. Shown when `action` = `Create Or Update Resource Group` | `Incremental` leaves resources that are not in the template alone. `Complete` deletes them. `Validation` only checks the template. |
| `enableDeploymentPrerequisites` | — | `pickList` | `None` | `None`, `ConfigureVMwithWinRM`, `ConfigureVMWithDGAgent` | No. Shown when `action` = `Create Or Update Resource Group` or `action` = `Select Resource Group` | Prepare the group's virtual machines: set up a WinRM listener, or install a deployment-group agent. |
| `ciServerConnection` | `deploymentGroupEndpoint` | `connection:generic` | — | — | Yes. Shown when (`action` = `Create Or Update Resource Group` or `action` = `Select Resource Group`) and `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` | Connection to the CI server that the agents register with. |
| `teamProject` | `project` | `string` | — | — | Yes. Shown when (`action` = `Create Or Update Resource Group` or `action` = `Select Resource Group`) and `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` | Project that owns the deployment group. |
| `deploymentGroupName` | — | `string` | — | — | Yes. Shown when (`action` = `Create Or Update Resource Group` or `action` = `Select Resource Group`) and `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` | Deployment group the agents join. |
| `copyCloudVMTags` | — | `boolean` | `true` | — | No. Shown when (`action` = `Create Or Update Resource Group` or `action` = `Select Resource Group`) and `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` | Copy each machine's tags to its agent. |
| `runAgentServiceAsUser` | — | `boolean` | `false` | — | No. Shown when (`action` = `Create Or Update Resource Group` or `action` = `Select Resource Group`) and `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` | Run the agent service under a named account, not the system account. |
| `userName` | — | `string` | — | — | Yes. Shown when `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` and `runAgentServiceAsUser` = `true` | Account for the agent service, such as `domain\user` or `user`. |
| `password` | — | `string` | — | — | No. Shown when `enableDeploymentPrerequisites` = `ConfigureVMWithDGAgent` and `runAgentServiceAsUser` = `true` | Password of that account. Use a secret variable. |
| `outputVariable` | — | `string` | — | — | No. Shown when (`action` = `Create Or Update Resource Group` or `action` = `Select Resource Group`) and (`enableDeploymentPrerequisites` = `ConfigureVMwithWinRM` or `enableDeploymentPrerequisites` = `None`) | Variable that receives the group's machine details, for later WinRM-based tasks. |
| `deploymentName` | — | `string` | — | — | No. Shown when `action` = `Create Or Update Resource Group` | Name of the deployment record. A name is generated when empty. |
| `deploymentOutputs` | — | `string` | — | — | No. Shown when `action` = `Create Or Update Resource Group` | Name of a variable that receives the deployment outputs as one JSON string. |
| `addSpnToEnvironment` | — | `boolean` | `false` | — | No. Shown when `action` = `Create Or Update Resource Group` | Let `overrideParameters` use `$servicePrincipalId` and `$servicePrincipalKey` from the connection. |
| `useWithoutJSON` | — | `boolean` | `false` | — | No. Shown when `action` = `Create Or Update Resource Group` | Set each output value as it is, without JSON encoding. |

## Outputs

None declared. `outputVariable` and `deploymentOutputs` name variables that the task sets.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. For a start, stop, restart or delete action, act on every virtual machine in the group, or on the group, and stop.
3. For `Create Or Update Resource Group`, deploy the template the same way as `InfraTemplateDeploy@1`.
4. With `enableDeploymentPrerequisites`, configure WinRM, or install and register an agent on each machine.
5. Set `outputVariable` and `deploymentOutputs` when they are given.

## Examples

Deploy a template to a group (prefer `InfraTemplateDeploy@1`):

```yaml
steps:
  - task: InfraGroupDeploy@1
    inputs:
      cloudConnection: prod-cloud
      action: Create Or Update Resource Group
      resourceGroupName: rg-legacy
      location: westeurope
      templateLocation: Linked artifact
      csmFile: infra/legacy.json
      deploymentMode: Incremental
```

## Migrating

See [task-map](../migration/task-map.md).
