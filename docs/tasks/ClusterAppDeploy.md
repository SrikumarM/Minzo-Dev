# ClusterAppDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; in the backlog.

## Purpose

Deploys or upgrades a Service Fabric application package on a cluster, with control over the
upgrade mode and its health checks. It can also give the cluster container registry
credentials for the deployment.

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
| `applicationPackagePath` | — | filePath | — | — | Yes | Folder of the packaged Service Fabric application. |
| `serviceConnectionName` | — | connection:generic | — | — | Yes | Connection to the cluster: its management endpoint, and a client certificate or user credentials. |
| `publishProfilePath` | — | filePath | — | — | No | Publish profile XML. It supplies upgrade settings and names an application parameters file. |
| `applicationParameterPath` | — | filePath | — | — | No | Application parameters file. When set, it replaces the one named in the publish profile. |
| `overrideApplicationParameter` | — | boolean | `false` | — | No | Replace parameter values in the parameters file with pipeline variables of the same name. |
| `compressPackage` | — | boolean | `false` | — | No | Compress the package before it is copied to the image store. |
| `copyPackageTimeoutSec` | — | string | — | — | No | Seconds allowed for the copy to the image store. |
| `registerPackageTimeoutSec` | — | string | — | — | No | Seconds allowed to register or unregister the application type. |
| `overwriteBehavior` | — | pickList | `SameAppTypeAndVersion` | `Always`, `Never`, `SameAppTypeAndVersion` | Yes | What happens when the application already exists and this is not an upgrade: replace it `Always`, `Never`, or only when the type and version are the same. |
| `skipUpgradeSameTypeAndVersion` | — | boolean | `false` | — | No | Skip the upgrade when the same application type and version already run. |
| `skipPackageValidation` | — | boolean | `false` | — | No | Skip the package check before the deployment. |
| `useDiffPackage` | — | boolean | `false` | — | No | Copy only the parts of the package that differ from the version on the cluster. |
| `overridePublishProfileSettings` | — | boolean | `false` | — | No | Ignore the profile's upgrade settings and use the upgrade inputs below. |
| `isUpgrade` | — | boolean | `true` | — | No. Shown when `overridePublishProfileSettings` = `true` | Upgrade the running application. When `false`, the application is removed and deployed again. |
| `unregisterUnusedVersions` | — | boolean | `true` | — | No | After the deployment, unregister application type versions that no application uses. |
| `upgradeMode` | — | pickList | `Monitored` | `Monitored`, `UnmonitoredAuto`, `UnmonitoredManual` | When `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` | How upgrade domains move on: with health checks (`Monitored`), automatically, or manually. |
| `FailureAction` | — | pickList | `Rollback` | `Rollback`, `Manual` | When `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | What a monitored upgrade does when health checks fail: roll back, or stop for a person to decide. |
| `UpgradeReplicaSetCheckTimeoutSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` | Seconds to wait for replicas to be safe before an upgrade domain starts. |
| `TimeoutSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` | Seconds allowed for each cluster operation. |
| `ForceRestart` | — | boolean | `false` | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` | Restart service hosts even when only configuration or data packages changed. |
| `HealthCheckRetryTimeoutSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Seconds to keep retrying a health check that fails. |
| `HealthCheckWaitDurationSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Seconds to wait after a domain is upgraded before the first health check. |
| `HealthCheckStableDurationSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Seconds that health must stay good before the next domain starts. |
| `UpgradeDomainTimeoutSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Seconds allowed for one upgrade domain. |
| `ConsiderWarningAsError` | — | boolean | `false` | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Treat health warnings as errors. |
| `DefaultServiceTypeHealthPolicy` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Default health policy for service types, as `unhealthyServices,unhealthyPartitionsPerService,unhealthyReplicasPerPartition` percentages. |
| `MaxPercentUnhealthyDeployedApplications` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Highest percentage of unhealthy deployed instances that still counts as healthy. |
| `UpgradeTimeoutSec` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Seconds allowed for the whole upgrade. |
| `ServiceTypeHealthPolicyMap` | — | string | — | — | No. Shown when `overridePublishProfileSettings` = `true` and `isUpgrade` = `true` and `upgradeMode` = `Monitored` | Health policy per service type, as a PowerShell hashtable string. |
| `configureDockerSettings` | — | boolean | `false` | — | No | Give the cluster container registry credentials for this deployment. |
| `registryCredentials` | — | pickList | `CloudEndpoint` | `CloudEndpoint`, `ContainerRegistryEndpoint`, `UsernamePassword` | When `configureDockerSettings` = `true` | Where the registry credentials come from: a `CloudEndpoint` connection, a `ContainerRegistryEndpoint` registry connection, or a `UsernamePassword` pair. |
| `dockerRegistryConnection` | `dockerRegistryEndpoint` | connection:registry | — | — | When `configureDockerSettings` = `true` and `registryCredentials` = `ContainerRegistryEndpoint` | Registry connection whose credentials the cluster uses to pull images. |
| `cloudConnection` | `cloudEndpoint` | connection:cloud | — | — | When `configureDockerSettings` = `true` and `registryCredentials` = `CloudEndpoint` | Cloud connection whose identity can pull from the cloud registry. |
| `registryUserName` | — | string | — | — | No. Shown when `configureDockerSettings` = `true` and `registryCredentials` = `UsernamePassword` | Registry user name. |
| `registryPassword` | — | string | — | — | No. Shown when `configureDockerSettings` = `true` and `registryCredentials` = `UsernamePassword` | Registry password. Pass it as a secret variable. |
| `passwordEncrypted` | — | boolean | `true` | — | No. Shown when `configureDockerSettings` = `true` and `registryCredentials` = `UsernamePassword` | The password is already encrypted with the cluster certificate, so the task passes it on as it is. |

## Outputs

None.

## Behaviour

1. Connect to the cluster with `serviceConnectionName`.
2. Read the publish profile and the application parameters file. With
   `overrideApplicationParameter: true`, replace parameter values with matching variables.
3. With `configureDockerSettings: true`, resolve the registry credentials that
   `registryCredentials` selects, and pass them to the deployment.
4. Copy the package to the image store and register the application type. The package is
   compressed first with `compressPackage: true`. Only the changed parts are copied with
   `useDiffPackage: true`.
5. When the application exists and `isUpgrade` is `true`, upgrade it. The profile's upgrade
   settings apply, or the upgrade inputs with `overridePublishProfileSettings: true`.
   Otherwise `overwriteBehavior` decides whether the application is replaced.
6. With `unregisterUnusedVersions: true`, unregister application type versions that nothing
   uses.
7. The task fails when any cluster operation fails or times out, or when a monitored upgrade
   rolls back.

## Examples

```yaml
steps:
  - task: ClusterAppDeploy@1
    inputs:
      applicationPackagePath: $(Pipeline.Workspace)/drop/pkg/OrdersApp
      serviceConnectionName: fabric-prod
      publishProfilePath: $(Pipeline.Workspace)/drop/PublishProfiles/Production.xml
      overwriteBehavior: SameAppTypeAndVersion
      overridePublishProfileSettings: true
      isUpgrade: true
      upgradeMode: Monitored
      FailureAction: Rollback
```

## Migrating

See [task-map](../migration/task-map.md).
