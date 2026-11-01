# ClusterComposeDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; in the backlog.

## Purpose

Deploys a Docker Compose application to a Service Fabric cluster, with registry credentials
for pulling its images.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents |
| Requirements | The Service Fabric SDK and its PowerShell module on the agent. Capability name: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `clusterConnection` | `serviceConnectionName` | connection:generic | — | — | Yes | Connection to the cluster: its management endpoint, and a client certificate or user credentials. |
| `composeFilePath` | — | filePath | `**/docker-compose.yml` | — | Yes | Compose file to deploy. Wildcards are allowed, and the pattern must match one file. |
| `applicationName` | — | string | `fabric:/Application1` | — | Yes | Name of the application on the cluster, in the `fabric:/Name` form. |
| `registryCredentials` | — | pickList | `CloudEndpoint` | `CloudEndpoint`, `ContainerRegistryEndpoint`, `UsernamePassword`, `None` | Yes | Where the registry credentials come from: a `CloudEndpoint` connection, a `ContainerRegistryEndpoint` registry connection, a `UsernamePassword` pair, or `None`. |
| `dockerRegistryConnection` | `dockerRegistryEndpointName` | connection:registry | — | — | No. Shown when `registryCredentials` = `ContainerRegistryEndpoint` | Registry connection whose credentials the cluster uses to pull images. |
| `cloudConnection` | `cloudEndpoint` | connection:cloud | — | — | When `registryCredentials` = `CloudEndpoint` | Cloud connection whose identity can pull from the cloud registry. |
| `registryUserName` | — | string | — | — | No. Shown when `registryCredentials` = `UsernamePassword` | Registry user name. |
| `registryPassword` | — | string | — | — | No. Shown when `registryCredentials` = `UsernamePassword` | Registry password. Pass it as a secret variable. |
| `passwordEncrypted` | — | boolean | `true` | — | No. Shown when `registryCredentials` = `UsernamePassword` | The password is already encrypted with the cluster certificate, so the task passes it on as it is. |
| `upgrade` | — | boolean | `false` | — | No | Upgrade the deployment when it already exists, instead of removing it first. |
| `deployTimeoutSec` | — | string | — | — | No | Seconds allowed for the deployment. |
| `removeTimeoutSec` | — | string | — | — | No | Seconds allowed to remove an existing deployment. |
| `getStatusTimeoutSec` | — | string | — | — | No | Seconds allowed for each status check. |

## Outputs

None.

## Behaviour

1. Connect to the cluster with `clusterConnection`.
2. Resolve the registry credentials that `registryCredentials` selects. With `None`, images are
   pulled without credentials.
3. When a deployment named `applicationName` exists, upgrade it with `upgrade: true`.
   Otherwise remove it, within `removeTimeoutSec`, and deploy again.
4. Deploy `composeFilePath` within `deployTimeoutSec`. Then poll its status until it is ready
   or fails, each check within `getStatusTimeoutSec`.
5. The task fails when the deployment fails or any step times out.

## Examples

```yaml
steps:
  - task: ClusterComposeDeploy@1
    inputs:
      clusterConnection: fabric-prod
      composeFilePath: deploy/server/docker-compose.yml
      applicationName: fabric:/Orders
      registryCredentials: ContainerRegistryEndpoint
      dockerRegistryConnection: registry-prod
      upgrade: true
```

## Migrating

See [task-map](../migration/task-map.md).
