# InfraTemplateDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys an infrastructure template, with its parameters, to a cloud scope: a management group, a subscription or a resource group. At resource group scope it can also delete the group.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | TBD. Set by the provider adapter (for example a cloud CLI or SDK on the agent). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `deploymentScope` | — | `pickList` | `Resource Group` | `Management Group`, `Subscription`, `Resource Group` | Yes | Level the template deploys at. |
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection with rights on the chosen scope. |
| `subscriptionId` | `subscriptionName` | `string` | — | — | Yes. Shown when `deploymentScope` != `Management Group` | ID of the subscription (cloud account) to deploy into. Give the ID, not the display name. |
| `action` | — | `pickList` | `Create Or Update Resource Group` | `Create Or Update Resource Group`, `DeleteRG` | Yes. Shown when `deploymentScope` = `Resource Group` | Create or update the resource group and deploy, or delete the resource group (`DeleteRG`). |
| `resourceGroupName` | — | `string` | — | — | Yes. Shown when `deploymentScope` = `Resource Group` | Resource group to deploy into or to delete. |
| `location` | — | `string` | — | — | Yes. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Region. At resource group scope it is used only when the group is created. At other scopes it is where the deployment record is kept. |
| `templateLocation` | — | `pickList` | `Linked artifact` | `Linked artifact`, `URL of the file` | Yes. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Take the template from a file in the workspace (`Linked artifact`) or from a URL. |
| `csmFileLink` | — | `string` | — | — | Yes. Shown when (`action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group`) and `templateLocation` = `URL of the file` | URL of the template file. |
| `csmParametersFileLink` | — | `string` | — | — | No. Shown when (`action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group`) and `templateLocation` = `URL of the file` | URL of the parameters file. |
| `csmFile` | — | `filePath` | — | — | Yes. Shown when (`action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group`) and `templateLocation` = `Linked artifact` | Path or pattern of the template file in the workspace. |
| `csmParametersFile` | — | `filePath` | — | — | No. Shown when (`action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group`) and `templateLocation` = `Linked artifact` | Path or pattern of the parameters file in the workspace. |
| `overrideParameters` | — | `multiLine` | — | — | No. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Template parameters to override, as `-name value` pairs. |
| `deploymentMode` | — | `pickList` | `Incremental` | `Incremental`, `Complete`, `Validation` | Yes. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | `Incremental` leaves resources that are not in the template alone. `Complete` deletes them. `Validation` only checks the template. |
| `deploymentName` | — | `string` | — | — | No. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Name of the deployment record. A name is generated when empty. |
| `deploymentOutputs` | — | `string` | — | — | No. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Name of a variable that receives the deployment outputs as one JSON string. |
| `addSpnToEnvironment` | — | `boolean` | `false` | — | No. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Let `overrideParameters` use `$servicePrincipalId` and `$servicePrincipalKey` from the connection. |
| `useWithoutJSON` | — | `boolean` | `false` | — | No. Shown when `action` = `Create Or Update Resource Group` or `deploymentScope` != `Resource Group` | Set each output value as it is, without JSON encoding. |

## Outputs

None declared. With `deploymentOutputs` set, a variable of that name holds the deployment outputs as JSON.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. With `action: DeleteRG`, delete the resource group and stop.
3. At resource group scope, create the group in `location` when it does not exist.
4. Read the template and parameters, from the workspace (`csmFile`, `csmParametersFile`) or from URLs (`csmFileLink`, `csmParametersFileLink`). A pattern that matches more than one file fails the task.
5. Apply `overrideParameters` on top of the parameters file.
6. Submit the deployment in `deploymentMode`. `Validation` checks the template and changes nothing.
7. Wait for the deployment to finish. A failed deployment fails the task and logs the provider's errors.
8. With `deploymentOutputs` set, write the outputs to that variable.

## Examples

Deploy a template to a resource group:

```yaml
steps:
  - task: InfraTemplateDeploy@1
    inputs:
      deploymentScope: Resource Group
      cloudConnection: prod-cloud
      subscriptionId: 00000000-0000-0000-0000-000000000000
      action: Create Or Update Resource Group
      resourceGroupName: rg-web-prod
      location: westeurope
      templateLocation: Linked artifact
      csmFile: infra/main.json
      csmParametersFile: infra/main.parameters.prod.json
      overrideParameters: -appName web-prod -sku S1
      deploymentMode: Incremental
      deploymentOutputs: infraOutputs
```

Validate a subscription-level template from a URL:

```yaml
steps:
  - task: InfraTemplateDeploy@1
    inputs:
      deploymentScope: Subscription
      cloudConnection: prod-cloud
      subscriptionId: 00000000-0000-0000-0000-000000000000
      location: westeurope
      templateLocation: URL of the file
      csmFileLink: https://templates.example.com/policy/main.json
      deploymentMode: Validation
```

## Migrating

See [task-map](../migration/task-map.md).
