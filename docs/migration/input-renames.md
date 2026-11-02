# Input renames

> Status: `agenthall-migrate` is implemented after v1 (2026-10-29); its generator reads these tables.

Every input name, alias, allowed value, default or output that carried a vendor product brand in
the source catalogue, and the generic name the platform uses instead. `agenthall-migrate`
applies these renames. Everything not listed here keeps its source name, casing included.
See [task-map.md](task-map.md) for task names.

`agenthall-migrate` reads every table headed `Platform task | Source input or value | Platform input or
value` and fails on a row it cannot read. It applies input and alias renames (the input is
renamed in the step), value renames (only on the input the row names) and output-variable
renames. Rows for a default, a type, a demand or a variable inside a default rename nothing in a
pipeline file, so it skips them. Keep new rows in one of the forms already used here.

Shared conventions: subscription or resource-manager connections become `cloudConnection`;
`ARM` becomes `Cloud`; hosted feed names become `platformFeed`; the source's
own-product connection becomes `platformServiceConnection`; an external CI server's prefix becomes `ci`.

## Build (map rows 1–27)

Inputs, aliases, allowed values and outputs that carry a vendor or third-party CI brand, with
the generic name the platform uses instead. Everything else on these task pages keeps the
source name. `agenthall-migrate` applies these renames when it converts a pipeline.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `ComposeServices@1` | `Azure Container Registry` (value of `containerregistrytype`) | `Cloud Container Registry` (value of `containerregistrytype`) |
| `ComposeServices@1` | `azureContainerRegistry` (input) | `cloudContainerRegistry` (input) |
| `ComposeServices@1` | `azureSubscriptionEndpoint` (alias) | `cloudConnectionEndpoint` (alias) |
| `ComposeServices@1` | `azureSubscription` (input) | `cloudConnection` (input) |
| `DotNetCli@1` | `azureSubscription` (input) | `cloudConnection` (input) |
| `DotNetCli@1` | `publishVstsFeed` (input) | `publishPlatformFeed` (input) |
| `DotNetCli@1` | `vstsFeed` (input) | `platformFeed` (input) |
| `EdgeModules@1` | `Azure Container Registry` (value of `containerregistrytype`) | `Cloud Container Registry` (value of `containerregistrytype`) |
| `EdgeModules@1` | `azureContainerRegistry` (input) | `cloudContainerRegistry` (input) |
| `EdgeModules@1` | `azureSubscriptionEndpoint` (input) | `registryCloudConnection` (input) |
| `EdgeModules@1` | `azureSubscription` (input) | `cloudConnection` (input) |
| `ExternalJobQueue@1` | `JENKINS_JOB_ID` (output variable) | `EXTERNAL_JOB_ID` (output variable) |
| `MavenBuild@1` | `azureSubscription` (input) | `cloudConnection` (input) |
| `SymbolsPublish@1` | `TeamServices` (value of `SymbolServerType`) | `SymbolStore` (value of `SymbolServerType`) |

## Deploy: cloud (rows 28–56)

Every input name, alias, allowed value, default and output that the S2 task pages changed
from the source task, because it carried a vendor brand or a product-specific service name.
Inputs that are not listed keep their source name exactly. Task names come from
[task-map.md](task-map.md). This table feeds `docs/migration/input-renames.md`.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `InfraTemplateDeploy@1` (from `AzureResourceManagerTemplateDeployment@3`) | input `azureResourceManagerConnection` | input `cloudConnection` |
| `InfraModuleDeploy@1` (from `BicepDeploy@0`) | input `azureResourceManagerConnection` | input `cloudConnection` |
| `InfraModuleDeploy@1` (from `BicepDeploy@0`) | input `bicepVersion` | input `moduleToolVersion` |
| `InfraModuleDeploy@1` (from `BicepDeploy@0`) | value `azureCloud` of `environment` | value `publicCloud` |
| `InfraModuleDeploy@1` (from `BicepDeploy@0`) | value `azureChinaCloud` of `environment` | value `chinaCloud` |
| `InfraModuleDeploy@1` (from `BicepDeploy@0`) | value `azureGermanCloud` of `environment` | value `germanCloud` |
| `InfraModuleDeploy@1` (from `BicepDeploy@0`) | value `azureUSGovernment` of `environment` | value `usGovernmentCloud` |
| `InfraGroupDeploy@1` (from `AzureResourceGroupDeployment@2`) | input `azureSubscription` | input `cloudConnection` |
| `InfraGroupDeploy@1` (from `AzureResourceGroupDeployment@2`) | input `teamServicesConnection` | input `ciServerConnection` |
| `InfraGroupDeploy@1` (from `AzureResourceGroupDeployment@2`) | input `copyAzureVMTags` | input `copyCloudVMTags` |
| `AppConfigExport@1` (from `AzureAppConfigurationExport@10`) | input `azureSubscription` | input `cloudConnection` |
| `AppConfigExport@1` (from `AzureAppConfigurationExport@10`) | input `AppConfigurationEndpoint` | input `ConfigStoreEndpoint` |
| `AppConfigExport@1` (from `AzureAppConfigurationExport@10`) | input `TreatKeyVaultErrorsAsWarning` | input `TreatVaultErrorsAsWarning` |
| `AppConfigImport@1` (from `AzureAppConfigurationImport@10`) | input `azureSubscription` | input `cloudConnection` |
| `AppConfigImport@1` (from `AzureAppConfigurationImport@10`) | input `AppConfigurationEndpoint` | input `ConfigStoreEndpoint` |
| `AppConfigSnapshot@1` (from `AzureAppConfigurationSnapshot@1`) | input `azureSubscription` | input `cloudConnection` |
| `AppConfigSnapshot@1` (from `AzureAppConfigurationSnapshot@1`) | input `AppConfigurationEndpoint` | input `ConfigStoreEndpoint` |
| `CloudWebAppDeploy@1` (from `AzureRmWebAppDeployment@5`) | value `AzureRM` of `ConnectionType` | value `CloudRM` |
| `CloudWebAppDeploy@1` (from `AzureRmWebAppDeployment@5`) | input `azureSubscription` | input `cloudConnection` |
| `CloudWebAppDeploy@1` (from `AzureRmWebAppDeployment@5`) | output `AppServiceApplicationUrl` | output `WebAppApplicationUrl` |
| `WebAppDeploy@1` (from `AzureWebApp@1`) | input `azureSubscription` | input `cloudConnection` |
| `WebAppDeploy@1` (from `AzureWebApp@1`) | output `AppServiceApplicationUrl` | output `WebAppApplicationUrl` |
| `WebAppContainerDeploy@1` (from `AzureWebAppContainer@1`) | input `azureSubscription` | input `cloudConnection` |
| `WebAppContainerDeploy@1` (from `AzureWebAppContainer@1`) | output `AppServiceApplicationUrl` | output `WebAppApplicationUrl` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | input `azureSubscription` | input `cloudConnection` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | value `Start Azure App Service` of `Action` | value `Start Web App` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | value `Stop Azure App Service` of `Action` | value `Stop Web App` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | value `Restart Azure App Service` of `Action` | value `Restart Web App` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | input `AppInsightsResourceGroupName` | input `MonitoringResourceGroupName` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | input `ApplicationInsightsResourceName` | input `MonitoringResourceName` |
| `WebAppManage@1` (from `AzureAppServiceManage@0`) | input `ApplicationInsightsWebTestName` | input `MonitoringWebTestName` |
| `WebAppSettings@1` (from `AzureAppServiceSettings@1`) | input `azureSubscription` | input `cloudConnection` |
| `CloudCli@1` (from `AzureCLI@3`) | value `azureRM` of `connectionType` | value `cloudRM` |
| `CloudCli@1` (from `AzureCLI@3`) | value `azureDevOps` of `connectionType` | value `ciServer` |
| `CloudCli@1` (from `AzureCLI@3`) | input `azureSubscription` | input `cloudConnection` |
| `CloudCli@1` (from `AzureCLI@3`) | alias `connectedServiceNameARM` of `azureSubscription` | merged into input `cloudConnection` |
| `CloudCli@1` (from `AzureCLI@3`) | input `azureDevOpsServiceConnection` | input `ciServerConnection` |
| `CloudCli@1` (from `AzureCLI@3`) | input `visibleAzLogin` | input `visibleCliLogin` |
| `CloudCli@1` (from `AzureCLI@3`) | input `keepAzSessionActive` | input `keepCliSessionActive` |
| `CloudServiceDeploy@1` (from `AzureCloudPowerShellDeployment@2`) | input `ARMConnectedServiceName` | input `cloudConnection` |
| `CloudServiceDeploy@1` (from `AzureCloudPowerShellDeployment@2`) | input `ARMStorageAccount` | input `cloudStorageAccount` |
| `CloudServiceDeploy@1` (from `AzureCloudPowerShellDeployment@2`) | input `KeyVault` | input `SecretVault` |
| `ContainerAppDeploy@1` (from `AzureContainerApps@1`) | input `azureSubscription` | input `cloudConnection` |
| `ContainerAppDeploy@1` (from `AzureContainerApps@1`) | alias `connectedServiceNameARM` of `azureSubscription` | merged into input `cloudConnection` |
| `ContainerAppDeploy@1` (from `AzureContainerApps@1`) | input `acrName` | input `registryName` |
| `ContainerAppDeploy@1` (from `AzureContainerApps@1`) | input `acrUsername` | input `registryUsername` |
| `ContainerAppDeploy@1` (from `AzureContainerApps@1`) | input `acrPassword` | input `registryPassword` |
| `CloudMySqlDeploy@1` (from `AzureMysqlDeployment@2`) | input `azureSubscription` | input `cloudConnection` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | input `azureConnectionType` | input `cloudConnectionType` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | value `ConnectedServiceNameARM` of `azureConnectionType` | value `cloudConnection` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | input `azureClassicSubscription` | input `cloudClassicConnection` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | input `azureSubscription` | input `cloudConnection` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | alias `ConnectedServiceNameARM` of `azureSubscription` | merged into input `cloudConnection` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | value `aadAuthenticationPassword` of `AuthenticationType` | value `directoryAuthenticationPassword` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | value `aadAuthenticationIntegrated` of `AuthenticationType` | value `directoryAuthenticationIntegrated` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | input `aadSqlUsername` | input `directorySqlUsername` |
| `CloudSqlDacpacDeploy@1` (from `SqlAzureDacpacDeployment@1`) | input `aadSqlPassword` | input `directorySqlPassword` |
| `CloudFileCopy@1` (from `AzureFileCopy@6`) | input `azureSubscription` | input `cloudConnection` |
| `CloudFileCopy@1` (from `AzureFileCopy@6`) | alias `ConnectedServiceNameARM` of `azureSubscription` | merged into input `cloudConnection` |
| `CloudFileCopy@1` (from `AzureFileCopy@6`) | value `AzureBlob` of `Destination` | value `CloudBlob` |
| `CloudFileCopy@1` (from `AzureFileCopy@6`) | value `AzureVMs` of `Destination` | value `CloudVMs` |
| `FunctionOnKubernetesDeploy@1` (from `AzureFunctionOnKubernetes@1`) | value `Azure Resource Manager` of `connectionType` | value `Cloud resource manager` |
| `FunctionOnKubernetesDeploy@1` (from `AzureFunctionOnKubernetes@1`) | input `azureSubscriptionConnection` | input `cloudConnection` |
| `FunctionOnKubernetesDeploy@1` (from `AzureFunctionOnKubernetes@1`) | alias `azureSubscriptionEndpoint` of `azureSubscriptionConnection` | alias `cloudConnectionEndpoint` |
| `FunctionOnKubernetesDeploy@1` (from `AzureFunctionOnKubernetes@1`) | input `azureResourceGroup` | input `cloudResourceGroup` |
| `FunctionAppDeploy@1` (from `AzureFunctionApp@2`) | input `connectedServiceNameARM` | input `cloudConnection` |
| `FunctionAppDeploy@1` (from `AzureFunctionApp@2`) | alias `azureSubscription` of `connectedServiceNameARM` | merged into input `cloudConnection` |
| `FunctionAppDeploy@1` (from `AzureFunctionApp@2`) | output `AppServiceApplicationUrl` | output `WebAppApplicationUrl` |
| `FunctionAppContainerDeploy@1` (from `AzureFunctionAppContainer@1`) | input `azureSubscription` | input `cloudConnection` |
| `FunctionAppContainerDeploy@1` (from `AzureFunctionAppContainer@1`) | output `AppServiceApplicationUrl` | output `WebAppApplicationUrl` |
| `VaultSecrets@1` (from `AzureKeyVault@2`) | input `azureSubscription` | input `cloudConnection` |
| `VaultSecrets@1` (from `AzureKeyVault@2`) | input `KeyVaultName` | input `VaultName` |
| `MonitorAlertsConfigure@1` (from `AzureMonitorAlerts@0`) | input `azureSubscription` | input `cloudConnection` |
| `MonitorAlertsConfigure@1` (from `AzureMonitorAlerts@0`) | value `Microsoft.Insights/components` of `ResourceType` | value `Provider.Insights/components` |
| `MonitorAlertsConfigure@1` (from `AzureMonitorAlerts@0`) | value `Microsoft.Web/sites` of `ResourceType` | value `Provider.Web/sites` |
| `MonitorAlertsConfigure@1` (from `AzureMonitorAlerts@0`) | value `Microsoft.Storage/storageAccounts` of `ResourceType` | value `Provider.Storage/storageAccounts` |
| `MonitorAlertsConfigure@1` (from `AzureMonitorAlerts@0`) | value `Microsoft.Compute/virtualMachines` of `ResourceType` | value `Provider.Compute/virtualMachines` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | input `azureSubscription` | input `cloudConnection` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | alias `ConnectedServiceNameARM` of `azureSubscription` | merged into input `cloudConnection` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | default of `Inline`: `# You can write your azure powershell scripts inline here. \n# You can also pass predefined and custom variables to this script using arguments` | default `# You can write your cloud powershell scripts inline here. \n# You can also pass predefined and custom variables to this script using arguments` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | input `azurePowerShellVersion` | input `cloudPowerShellVersion` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | alias `TargetAzurePs` of `azurePowerShellVersion` | alias `TargetCloudPs` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | input `preferredAzurePowerShellVersion` | input `preferredCloudPowerShellVersion` |
| `CloudPowerShell@1` (from `AzurePowerShell@5`) | alias `CustomTargetAzurePs` of `preferredAzurePowerShellVersion` | alias `CustomTargetCloudPs` |
| `SpringAppDeploy@1` (from `AzureSpringCloud@0`) | input `azureSubscription` | input `cloudConnection` |
| `SpringAppDeploy@1` (from `AzureSpringCloud@0`) | input `AzureSpringCloud` | input `SpringService` |
| `ScaleSetDeploy@1` (from `AzureVmssDeployment@1`) | input `azureSubscription` | input `cloudConnection` |
| `MachineImageBuild@1` (from `PackerBuild@1`) | input `azureResourceGroup` | input `cloudResourceGroup` |
| `MachineImageBuild@1` (from `PackerBuild@1`) | value `MicrosoftWindowsServer:WindowsServer:2012-R2-Datacenter:windows` of `baseImage` | value `WindowsServer:WindowsServer:2012-R2-Datacenter:windows` |
| `MachineImageBuild@1` (from `PackerBuild@1`) | value `MicrosoftWindowsServer:WindowsServer:2016-Datacenter:windows` of `baseImage` | value `WindowsServer:WindowsServer:2016-Datacenter:windows` |
| `MachineImageBuild@1` (from `PackerBuild@1`) | value `MicrosoftWindowsServer:WindowsServer:2012-Datacenter:windows` of `baseImage` | value `WindowsServer:WindowsServer:2012-Datacenter:windows` |
| `MachineImageBuild@1` (from `PackerBuild@1`) | value `MicrosoftWindowsServer:WindowsServer:2008-R2-SP1:windows` of `baseImage` | value `WindowsServer:WindowsServer:2008-R2-SP1:windows` |
| `PolicyComplianceGate@1` (from `AzurePolicyCheckGate@0`) | input `azureSubscription` | input `cloudConnection` |

## Deploy (rows 57–76)

The platform clones task inputs from the latest source version, except where an input name,
alias or value carries a vendor product brand. This page records each generic replacement in
the Deploy tasks of [task-map](task-map.md) rows 57–76. `agenthall-migrate` uses it to
rewrite inputs.

Rows without an entry here keep their source inputs unchanged. Inputs that the platform adds
(*extension* on the task pages) are not listed, because the source has nothing to rename.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `K8sManifest@1` | Value of `connectionType`: `azureResourceManager` | `cloud` |
| `K8sManifest@1` | Input `azureSubscriptionConnection` | `cloudConnection` |
| `K8sManifest@1` | Alias `azureSubscriptionEndpoint` | `cloudEndpoint` |
| `K8sManifest@1` | Input `azureResourceGroup` | `cloudResourceGroup` |
| `K8sManifest@1` | Default of `resourceType`: `Microsoft.ContainerService/managedClusters` | `managedCluster` |
| `HttpRequest@1` | Value of `connectionType`: `connectedServiceNameARM` | `connectedServiceNameCloud` |
| `HttpRequest@1` | Value of `connectionType`: `connectedServiceNameAzureDevOps` | `connectedServiceNamePlatform` |
| `HttpRequest@1` | Input `azureServiceConnection` | `cloudServiceConnection` |
| `HttpRequest@1` | Alias `connectedServiceNameARM` | `connectedServiceNameCloud` |
| `HttpRequest@1` | Alias `azureSubscription` | `cloudConnection` |
| `HttpRequest@1` | Input `azureDevOpsServiceConnection` | `platformServiceConnection` |
| `HttpRequest@1` | Alias `connectedServiceNameAzureDevOps` | `connectedServiceNamePlatform` |
| `HttpRequest@1` | Variable in the default of `headers`: `$(system.CollectionUri)` | `$(System.ServerUri)` |
| `HttpRequest@1` | Variable in the default of `headers`: `$(system.TeamProjectId)` | `$(System.ProjectId)` |
| `HelmRun@1` | Value of `connectionType`: `Azure Resource Manager` | `Cloud` |
| `HelmRun@1` | Default of `connectionType`: `Azure Resource Manager` | `Cloud` |
| `HelmRun@1` | Input `azureSubscription` | `cloudConnection` |
| `HelmRun@1` | Alias `azureSubscriptionEndpoint` | `cloudEndpoint` |
| `HelmRun@1` | Input `azureResourceGroup` | `cloudResourceGroup` |
| `HelmRun@1` | Input `azureSubscriptionForACR` | `cloudConnectionForRegistry` |
| `HelmRun@1` | Alias `azureSubscriptionEndpointForACR` | `cloudEndpointForRegistry` |
| `HelmRun@1` | Input `azureResourceGroupForACR` | `cloudResourceGroupForRegistry` |
| `HelmRun@1` | Input `azureContainerRegistry` | `cloudContainerRegistry` |
| `HelmRun@1` | Input `chartNameForACR` | `chartNameForRegistry` |
| `HelmRun@1` | Input `chartPathForACR` | `chartPathForRegistry` |
| `KubectlRun@1` | Value of `connectionType`: `Azure Resource Manager` | `Cloud` |
| `KubectlRun@1` | Input `azureSubscriptionEndpoint` | `cloudEndpoint` |
| `KubectlRun@1` | Input `azureResourceGroup` | `cloudResourceGroup` |
| `KubectlRun@1` | Value of `containerRegistryType`: `Azure Container Registry` | `Cloud Container Registry` |
| `KubectlRun@1` | Default of `containerRegistryType`: `Azure Container Registry` | `Cloud Container Registry` |
| `KubectlRun@1` | Input `azureSubscriptionEndpointForSecrets` | `cloudEndpointForSecrets` |
| `KubectlRun@1` | Input `azureContainerRegistry` | `cloudContainerRegistry` |
| `ClusterAppDeploy@1` | Value of `registryCredentials`: `AzureResourceManagerEndpoint` | `CloudEndpoint` |
| `ClusterAppDeploy@1` | Default of `registryCredentials`: `AzureResourceManagerEndpoint` | `CloudEndpoint` |
| `ClusterAppDeploy@1` | Input `azureSubscription` | `cloudConnection` |
| `ClusterAppDeploy@1` | Alias `azureSubscriptionEndpoint` | `cloudEndpoint` |
| `ClusterComposeDeploy@1` | Value of `registryCredentials`: `AzureResourceManagerEndpoint` | `CloudEndpoint` |
| `ClusterComposeDeploy@1` | Default of `registryCredentials`: `AzureResourceManagerEndpoint` | `CloudEndpoint` |
| `ClusterComposeDeploy@1` | Input `azureSubscription` | `cloudConnection` |
| `ClusterComposeDeploy@1` | Alias `azureSubscriptionEndpoint` | `cloudEndpoint` |
| `SshCommand@1` | Input `enableRemoteVsoCommands` | `enableRemoteLoggingCommands` |

### Other deviations from the source

These are not brand renames, but `agenthall-migrate` must know them.

| Platform task | Source | Platform |
|---|---|---|
| `IISRemoteDeploy@1` | Default of `WebSitePhysicalPathAuth` is the label `Application User (Pass-through)` | Default is the value `WebSiteUserPassThrough` |
| `HttpRequest@1` | `serviceConnection` is required when `connectionType = connectedServiceName` | Also not required when the *extension* input `url` is set |
| `HttpRequest@1` | Runs in agentless jobs only | Also runs on an agent (*extension*). `waitForCompletion: 'true'` stays server-only |
| `IISSiteManage@1` | `ActionIISWebsite` allows `CreateOrUpdateWebsite`, `StartWebsite`, `StopWebsite` | Adds `RestoreBackup` (*extension*). `StartStopWebsiteName` is also required for it |
| `SshCommand@1` | Remote output lines in the source's logging-command syntax | `##ci[...]` lines, under `enableRemoteLoggingCommands` |

## Package and Test (rows 77–105)

Every input name, alias, value, default or demand in this slice that carried a vendor brand, and
the generic name the platform uses instead. All other inputs keep their source names, casing,
aliases, defaults and allowed values. See [../task-map.md](task-map.md) for the rules.

Feed-auth tasks use one scheme: `azureDevOpsServiceConnection` and `adoServiceConnection`
become `feedConnection`, and `workloadIdentityServiceConnection` becomes
`federatedFeedConnection`. Because both names are kept on every task (one as the input, one as
its alias), `feedConnection` works on all of them.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `CargoFeedAuth@1` | input `azureDevOpsServiceConnection` | `feedConnection` |
| `CargoFeedAuth@1` | alias `workloadIdentityServiceConnection` | alias `federatedFeedConnection` |
| `GradleFeedAuth@1` | input `adoServiceConnection` | `feedConnection` |
| `MavenFeedAuth@1` | input `azureDevOpsServiceConnection` | `feedConnection` |
| `MavenFeedAuth@1` | alias `workloadIdentityServiceConnection` | alias `federatedFeedConnection` |
| `NpmFeedAuth@1` | input `azureDevOpsServiceConnection` | `feedConnection` |
| `NpmFeedAuth@1` | alias `workloadIdentityServiceConnection` | alias `federatedFeedConnection` |
| `NuGetFeedAuth@1` | input `azureDevOpsServiceConnection` | `feedConnection` |
| `NuGetFeedAuth@1` | alias `workloadIdentityServiceConnection` | alias `federatedFeedConnection` |
| `PipFeedAuth@1` | input `azureDevOpsServiceConnection` | `feedConnection` |
| `PipFeedAuth@1` | alias `workloadIdentityServiceConnection` | alias `federatedFeedConnection` |
| `TwineFeedAuth@1` | input `azureDevOpsServiceConnection` | `feedConnection` |
| `TwineFeedAuth@1` | alias `workloadIdentityServiceConnection` | alias `federatedFeedConnection` |
| `NuGetCli@1` | input `vstsFeed` (alias `feedRestore`, kept) | `platformFeed` (alias `feedRestore`) |
| `NuGetCli@1` | input `publishVstsFeed` (alias `feedPublish`, kept) | `publishPlatformFeed` (alias `feedPublish`) |
| `GenericPackages@1` | input `workloadIdentityServiceConnection` | `federatedFeedConnection` |
| `GenericPackages@1` | alias `adoServiceConnection` | alias `feedConnection` |
| `GenericPackages@1` | alias `azureDevOpsServiceConnection` | alias `feedConnection` (merged with the alias above) |
| `MobileAppTest@1` | `artifactsDirectory` default `$(Build.ArtifactStagingDirectory)/AppCenterTest` | default `$(Build.ArtifactStagingDirectory)/MobileAppTest` |
| `LoadTestRun@1` | input `azureSubscription` | `cloudConnection` |
| `LoadTestRun@1` | alias `connectedServiceNameARM` | alias `connectedServiceNameCloud` |
| `LoadTestRun@1` | `outputVariableName` default `ALTOutputVar` (also the output name) | default `LoadTestOutputVar` |
| `LoadTestRun@1` | output variable `ALTOutputVar` | output variable `LoadTestOutputVar` |
| `TestResultsPublish@1` | `testResultsFormat` value `VSTest` | value `TRX` |
| `TestPlatformRun@1` | input `azureSubscription` (alias `ConnectedServiceName`, kept) | `cloudConnection` (alias `ConnectedServiceName`) |
| `TestPlatformRun@1` | input `vstestLocationMethod` | `testPlatformLocationMethod` |
| `TestPlatformRun@1` | input `vsTestVersion` | `testPlatformVersion` |
| `TestPlatformRun@1` | input `vstestLocation` | `testPlatformLocation` |
| `TestPlatformRun@1` | demand `vstest` | demand `testplatform` (name not final) |

## Tool and Utility (rows 106–130)

Every input name, value, type or output in this slice that carried a vendor brand, and the
generic name the platform uses instead. All other inputs keep their source names, casing,
aliases, defaults and allowed values. See [../task-map.md](task-map.md) for the rules.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `InstallJava@1` | `jdkSourceOption` value `AzureStorage` | `jdkSourceOption` value `CloudStorage` |
| `InstallJava@1` | `azureResourceManagerEndpoint` | `cloudResourceManagerEndpoint` |
| `InstallJava@1` | `azureStorageAccountName` | `cloudStorageAccountName` |
| `InstallJava@1` | `azureContainerName` | `cloudContainerName` |
| `InstallJava@1` | `azureCommonVirtualFile` | `cloudCommonVirtualFile` |
| `InstallJava@1` | `azureResourceGroupName` | `cloudResourceGroupName` |
| `InstallJava@1` | type of `azureResourceManagerEndpoint`: `connectedService:AzureRM` | type of `cloudResourceManagerEndpoint`: `connection:cloud` |
| `LoadBalancerMembership@1` | `azureSubscription` (alias `ConnectedServiceName`, kept) | `cloudConnection` (alias `ConnectedServiceName`) |
| `LoadBalancerMembership@1` | type of `azureSubscription`: `connectedService:AzureRM` | type of `cloudConnection`: `connection:cloud` |
| `StaticSiteDeploy@1` | `azure_static_web_apps_api_token` | `cloud_static_web_apps_api_token` |
| `StaticSiteDeploy@1` | `azure_access_token` | `cloud_access_token` |
| `StaticSiteDeploy@1` | output variable `AZURESTATICWEBAPP_STATIC_WEB_APP_URL` | output variable `STATICSITEDEPLOY_STATIC_WEB_APP_URL` |

## Utility (rows 131–150)

Inputs and values in this slice that carry a vendor brand, and the generic name the platform
uses instead. Every other input keeps its source name, casing, aliases, defaults and allowed
values. See [../task-map.md](task-map.md) for the task names.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `PullRequestComment@1` | `gitHubConnection` | `gitConnection` |
| `GitReleaseManage@1` | `gitHubConnection` | `gitConnection` |

## Utility (rows 151–167)

Each row is an input name, alias, allowed value or default value whose source form carries a
vendor product brand, or names the external CI server. It gets a generic platform form.
`agenthall-migrate` applies these renames when it converts a task. Inputs not listed keep
their source names, casing, aliases, defaults and allowed values unchanged.

Tasks in this slice with no renames: `InstallSigningCertificate@1`,
`InstallProvisioningProfile@1`, `SshKeySetup@1`, `InstallTaskNodeRunner@1`,
`BuildArtifactPublish@1`, `ArtifactPublish@1`, `RunMetadataPublish@1`,
`WorkItemQueryGate@1`, `ReviewAppResource@1`, `ClusterPowerShell@1`,
`ClusterAppVersionUpdate@1`, `ClusterManifestUpdate@1`.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `ImageSign@1` | value `azureKeyVault` of `plugin` (also its default) | `cloudKeyVault` |
| `ImageSign@1` | input `akvPluginVersion` | `kvPluginVersion` |
| `ImageSign@1` | input `azurekvServiceConection` | `kvServiceConection` (source spelling of "Conection" kept) |
| `FunctionInvoke@1` | input `azureSubscription` | `cloudConnection` |
| `FunctionInvoke@1` | alias `azureServiceConnection` | `cloudServiceConnection` |
| `FunctionInvoke@1` | alias `connectedServiceARM` | `connectedServiceCloud` |
| `FunctionInvoke@1` | `$(system.CollectionUri)` in the default of `headers` | `$(system.ServerUri)` |
| `FunctionInvoke@1` | `$(system.TeamProjectId)` in the default of `headers` | `$(system.ProjectId)` |
| `ExternalJobArtifactDownload@1` | input `jenkinsServerConnection` | `ciServerConnection` |
| `ExternalJobArtifactDownload@1` | input `jenkinsJobType` | `ciJobType` |
| `ExternalJobArtifactDownload@1` | default `jenkinsArtifacts` of `saveTo` | `ciArtifacts` |
| `ExternalJobArtifactDownload@1` | input `jenkinsBuild` | `ciBuild` |
| `ExternalJobArtifactDownload@1` | input `jenkinsBuildNumber` | `ciBuildNumber` |
| `ExternalJobArtifactDownload@1` | input `startJenkinsBuildNumber` | `startCiBuildNumber` |
| `ExternalJobArtifactDownload@1` | value `azureStorage` of `artifactProvider` (also its default) | `objectStorage` |
| `ExternalJobArtifactDownload@1` | input `ConnectedServiceNameARM` | `ConnectedServiceNameCloud` |
| `MessageBusPublish@1` | input `azureSubscription` | `cloudConnection` |
| `MessageBusPublish@1` | input `serviceBusQueueName` | `messageBusQueueName` |
| `MessageBusPublish@1` | input `serviceBusNamespace` | `messageBusNamespace` |
| `MonitorAlertGate@1` | input `connectedServiceNameARM` | `connectedServiceNameCloud` |

Notes:
- Aliases that carry no brand are kept, for example `serverEndpoint` on
  `ExternalJobArtifactDownload@1` and `connectedServiceName` on `MessageBusPublish@1`.
- The `FunctionInvoke@1` `headers` default also uses `$(system.HostType)`,
  `$(system.TimelineId)` and `$(system.TaskInstanceId)`. They carry no brand and are kept, but
  the platform does not define them yet (TBD).

## Older tasks folded into newer ones

Source tasks that are older forms of another source task map to the same platform task (see
[task-map.md](task-map.md)). Their inputs differ in name only, not in brand, and the renames
below apply to every source task that maps to the platform task.

| Platform task | Source input or value | Platform input or value |
|---|---|---|
| `InstallNode@1` | `versionSpec` (input) | `version` (input) |
| `MobileAppTest@1` | `uitestStoreFile` (input) | `uitestStorePath` (input) |
| `NuGetCli@1` | `verbosity` (input) | `verbosityRestore` (input) |
| `BashScript@1` | `scriptPath` (input) | `filePath` (input) |
| `BashScript@1` | `args` (input) | `arguments` (input) |
| `BashScript@1` | `cwd` (input) | `workingDirectory` (input) |
| `BashScript@1` | `failOnStandardError` (input) | `failOnStderr` (input) |
