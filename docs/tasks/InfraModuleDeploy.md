# InfraModuleDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys an infrastructure module, written in a template language that compiles to the cloud's template format. It runs as a plain deployment or as a deployment stack, which tracks the resources it manages. It can also validate, preview the changes (what-if), or delete a stack.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The module compiler is downloaded at `moduleToolVersion`. Other demands: TBD by the provider adapter. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `type` | — | `pickList` | `deployment` | `deployment`, `deploymentStack` | Yes | Run a plain deployment, or a deployment stack that tracks and manages its resources. |
| `operation` | — | `pickList` | `create` | `create`, `validate`, `whatIf`, `delete` | Yes. Shown when `type` = `deployment` or (`type` = `deploymentStack` and `operation` != `whatIf`) | What to do. Deployments support `create`, `validate` and `whatIf`. Stacks support `create`, `validate` and `delete`. |
| `scope` | — | `pickList` | `resourceGroup` | `resourceGroup`, `subscription`, `managementGroup`, `tenant` | Yes | Level the module deploys at. |
| `name` | — | `string` | — | — | No | Name of the deployment or stack. Generated when empty. |
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection used for the deployment. |
| `subscriptionId` | — | `string` | — | — | Yes. Shown when `scope` != `tenant` and `scope` != `managementGroup` | Subscription (cloud account) ID. Needed at resource group and subscription scope. |
| `resourceGroupName` | — | `string` | — | — | Yes. Shown when `scope` = `resourceGroup` | Target resource group. |
| `location` | — | `string` | — | — | No. Shown when `scope` != `resourceGroup` | Region that keeps the deployment record. Needed at subscription, management group and tenant scope. |
| `tenantId` | — | `string` | — | — | Yes. Shown when `scope` = `tenant` | Tenant ID, for tenant scope. |
| `managementGroupId` | — | `string` | — | — | Yes. Shown when `scope` = `managementGroup` | Management group ID, for management group scope. |
| `templateFile` | — | `filePath` | — | — | No | Path to the module file. |
| `parametersFile` | — | `filePath` | — | — | No | Path to a parameters file, in JSON or in the module language's own format. |
| `parameters` | — | `multiLine` | — | — | No | Inline parameters as a JSON or YAML object. They win over the parameters file. |
| `actionOnUnmanageResources` | — | `pickList` | `detach` | `delete`, `detach` | Yes. Shown when `type` = `deploymentStack` | What the stack does with resources that left the module: delete them or detach them. |
| `actionOnUnmanageResourceGroups` | — | `pickList` | — | `delete`, `detach` | No. Shown when `type` = `deploymentStack` | The same choice, for resource groups that left the module. |
| `actionOnUnmanageManagementGroups` | — | `pickList` | — | `delete`, `detach` | No. Shown when `type` = `deploymentStack` | The same choice, for management groups that left the module. |
| `denySettingsMode` | — | `pickList` | `none` | `none`, `denyDelete`, `denyWriteAndDelete` | Yes. Shown when `type` = `deploymentStack` | Lock on the managed resources: none, block deletes, or block writes and deletes. |
| `denySettingsExcludedActions` | — | `string` | — | — | No. Shown when `type` = `deploymentStack` and `denySettingsMode` != `none` | Comma-separated actions the lock still allows. |
| `denySettingsExcludedPrincipals` | — | `string` | — | — | No. Shown when `type` = `deploymentStack` and `denySettingsMode` != `none` | Comma-separated principal IDs the lock does not apply to. |
| `denySettingsApplyToChildScopes` | — | `boolean` | `false` | — | No. Shown when `type` = `deploymentStack` and `denySettingsMode` != `none` | Apply the lock to child scopes of the managed resources too. |
| `bypassStackOutOfSyncError` | — | `boolean` | `false` | — | No. Shown when `type` = `deploymentStack` | Go on even when the stack is out of step with what is deployed. |
| `description` | — | `string` | — | — | No | Free-text description of the deployment or stack. |
| `tags` | — | `multiLine` | — | — | No. Shown when `type` = `deploymentStack` | Tags for the stack, as a JSON or YAML object. |
| `moduleToolVersion` | — | `string` | — | — | No | Version of the module compiler, such as `0.38.5`. Latest when empty. |
| `maskedOutputs` | — | `string` | — | — | No | Comma-separated output names whose values are masked as secrets. |
| `environment` | — | `pickList` | `publicCloud` | `publicCloud`, `chinaCloud`, `germanCloud`, `usGovernmentCloud` | No | Cloud environment (public or a sovereign region) to target. |
| `whatIfExcludeChangeTypes` | — | `string` | — | — | No. Shown when `operation` = `whatIf` | Comma-separated change types to leave out of the what-if preview, such as `noChange`. |
| `validationLevel` | — | `pickList` | — | `provider`, `template`, `providerNoRbac` | No. Shown when `type` = `deployment` and (`operation` = `validate` or `operation` = `whatIf`) | Depth of validation: provider checks, template only, or provider checks without access-control checks. |

## Outputs

None declared. Every output of the module becomes a variable of the same name for later steps. Outputs named in `maskedOutputs` are set as secrets.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Install the module compiler at `moduleToolVersion`, or the latest version.
3. Compile `templateFile`, and merge `parametersFile` with the inline `parameters`.
4. Run `operation` at `scope`, as a plain deployment or as a stack (`type`). `validate` and `whatIf` change nothing.
5. For a stack, apply the `actionOnUnmanage*` choices to resources that left the module, and apply the deny settings.
6. Wait for the operation to finish. A failure fails the task.
7. Set each module output as a variable. Mask those in `maskedOutputs`.

## Examples

Deploy a module to a resource group:

```yaml
steps:
  - task: InfraModuleDeploy@1
    inputs:
      type: deployment
      operation: create
      scope: resourceGroup
      cloudConnection: prod-cloud
      subscriptionId: 00000000-0000-0000-0000-000000000000
      resourceGroupName: rg-web-prod
      templateFile: infra/main.mod
      parametersFile: infra/prod.parameters.json
      maskedOutputs: storageConnectionString
```

Preview changes before a deployment:

```yaml
steps:
  - task: InfraModuleDeploy@1
    inputs:
      type: deployment
      operation: whatIf
      scope: subscription
      cloudConnection: prod-cloud
      subscriptionId: 00000000-0000-0000-0000-000000000000
      location: westeurope
      templateFile: infra/subscription.mod
      whatIfExcludeChangeTypes: noChange,ignore
```

## Migrating

See [task-map](../migration/task-map.md).
