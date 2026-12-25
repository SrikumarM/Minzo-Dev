# Task map: source catalogue → platform tasks

> Status: `minzo-migrate` is implemented after v1 (2026-10-29); its generator reads this table.

This is the canonical map from every task in the Azure Pipelines task reference to the
platform's own task. Writers of `docs/tasks/*` use it for names and tiers, and `minzo-migrate`
uses it to rename tasks. It is the only place, together with
[README.md](README.md), that names source tasks.

## Rules

- **Name.** Every platform task has its own PascalCase name, and it never equals the source
  name. Every task is versioned `@1`.
- **Older versions.** A source task that is an older form of another source task maps to the
  newer one's platform task, so each function has one platform task. A `check ...` note names what
  an input rename cannot carry over; `minzo-migrate` puts it in a TODO comment.
- **Inputs.** Inputs are cloned from the **latest** version of the source task: names, casing,
  aliases, types, defaults, allowed values and visibility rules. The one exception: an input
  name or value that carries a vendor product brand gets a generic replacement, recorded in
  [input-renames.md](input-renames.md).
- **Platform extensions** are inputs the platform adds that the source lacks, such as IIS
  backups. They are marked *extension* on the task page.
- **Tier**, which decides when the task is implemented. Every task page exists now regardless, except those
  of the removed Gated tasks:

  | Tier | When implemented |
  |---|---|
  | T1 | v1 |
  | T2 | after the v1 core |
  | T3 | backlog |
  | Cloud | provider-pluggable through a cloud connection kind; backlog, except `CloudCli@1`, which is built |
  | Svc | needs a platform service that does not exist yet (feeds, test plans, symbols, code scanning, work items); backlog |
  | Gated | logged in to remote machines over SSH or WinRM; removed 2026-12-25, so a compile error. Run the steps on an agent installed on that machine |
  | Dep | deprecated at the source; spec only, not planned |
- **Source versions** are the latest the reference lists. A writer who finds a newer one
  corrects the row.
- **Note.** A Svc row names the platform service the task needs (`needs ...`), and a Dep row
  names its replacement task when it has one (`use ...`). `minzo-migrate` puts both in its TODO
  comments, and its generator fails on a Svc row without `needs `.

## Map

| # | Source task (latest) | Platform task | Category | Tier | Note |
|---|---|---|---|---|---|
| 1 | DotNetCoreCLI@2 | DotNetCli@1 | Build | T2 | |
| 2 | AdvancedSecurity-Codeql-Init@1 | CodeScanInit@1 | Build | Svc | needs the code-scanning store |
| 3 | AdvancedSecurity-Codeql-Analyze@1 | CodeScanAnalyze@1 | Build | Svc | needs the code-scanning store |
| 4 | AdvancedSecurity-Publish@1 | CodeScanPublish@1 | Build | Svc | needs the code-scanning store |
| 5 | AndroidBuild@1 | AndroidEmulatorBuild@1 | Build | Dep | use `GradleBuild@1` |
| 6 | AndroidSigning@3 | ApkSign@1 | Build | T3 | |
| 7 | Ant@1 | AntBuild@1 | Build | T3 | |
| 8 | AzureIoTEdge@2 | EdgeModules@1 | Build | Cloud | |
| 9 | CMake@1 | CMakeBuild@1 | Build | T3 | |
| 10 | ContainerBuild@0 | ImageBuild@1 | Build | T3 | |
| 11 | Docker@2 | Docker@1 | Build | T1 | |
| 12 | DockerCompose@1 | ComposeServices@1 | Build | T1 | |
| 13 | DownloadGitHubNugetPackage@1 | GitHostNuGetDownload@1 | Build | Dep | use `NuGetCli@1` |
| 14 | Go@0 | GoCli@1 | Build | T2 | |
| 15 | Gradle@4 | GradleBuild@1 | Build | T2 | |
| 16 | Grunt@0 | GruntRun@1 | Build | T3 | |
| 17 | gulp@1 | GulpRun@1 | Build | T3 | |
| 18 | PublishSymbols@2 | SymbolsPublish@1 | Build | Svc | needs the symbol store |
| 19 | JenkinsQueueJob@2 | ExternalJobQueue@1 | Build | T3 | external CI server |
| 20 | Maven@4 | MavenBuild@1 | Build | T2 | |
| 21 | MSBuild@1 | MsBuildRun@1 | Build | T2 | |
| 22 | SonarQubePrepare@8 | CodeQualityPrepare@1 | Build | T3 | |
| 23 | SonarQubeAnalyze@8 | CodeQualityAnalyze@1 | Build | T3 | |
| 24 | SonarQubePublish@8 | CodeQualityPublish@1 | Build | T3 | |
| 25 | VSBuild@1 | SolutionBuild@1 | Build | T2 | |
| 26 | Xcode@5 | XcodeBuild@1 | Build | T3 | |
| 27 | XcodePackageiOS@0 | IosPackage@1 | Build | Dep | use `XcodeBuild@1` |
| 28 | AppCenterDistribute@3 | MobileAppDistribute@1 | Deploy | Cloud | |
| 29 | AzureResourceManagerTemplateDeployment@3 | InfraTemplateDeploy@1 | Deploy | Cloud | |
| 30 | BicepDeploy@0 | InfraModuleDeploy@1 | Deploy | Cloud | |
| 31 | AzureResourceGroupDeployment@2 | InfraGroupDeploy@1 | Deploy | Dep | use `InfraTemplateDeploy@1` |
| 32 | AzureAppConfigurationExport@10 | AppConfigExport@1 | Deploy | Cloud | |
| 33 | AzureAppConfigurationImport@10 | AppConfigImport@1 | Deploy | Cloud | |
| 34 | AzureAppConfigurationSnapshot@1 | AppConfigSnapshot@1 | Deploy | Cloud | |
| 35 | AzureWebPowerShellDeployment@1 | WebAppPowerShellDeploy@1 | Deploy | Dep | use `WebAppDeploy@1` |
| 36 | AzureRmWebAppDeployment@5 | CloudWebAppDeploy@1 | Deploy | Cloud | |
| 37 | AzureWebApp@1 | WebAppDeploy@1 | Deploy | Cloud | |
| 38 | AzureWebAppContainer@1 | WebAppContainerDeploy@1 | Deploy | Cloud | |
| 39 | AzureAppServiceManage@0 | WebAppManage@1 | Deploy | Cloud | |
| 40 | AzureAppServiceSettings@1 | WebAppSettings@1 | Deploy | Cloud | |
| 41 | AzureCLI@3 | CloudCli@1 | Deploy | Cloud | |
| 42 | AzureCloudPowerShellDeployment@2 | CloudServiceDeploy@1 | Deploy | Cloud | |
| 43 | AzureContainerApps@1 | ContainerAppDeploy@1 | Deploy | Cloud | |
| 44 | AzureMysqlDeployment@2 | CloudMySqlDeploy@1 | Deploy | Cloud | |
| 45 | SqlAzureDacpacDeployment@1 | CloudSqlDacpacDeploy@1 | Deploy | Cloud | |
| 46 | AzureFileCopy@6 | CloudFileCopy@1 | Deploy | Cloud | |
| 47 | AzureFunctionOnKubernetes@1 | FunctionOnKubernetesDeploy@1 | Deploy | Cloud | |
| 48 | AzureFunctionApp@2 | FunctionAppDeploy@1 | Deploy | Cloud | |
| 49 | AzureFunctionAppContainer@1 | FunctionAppContainerDeploy@1 | Deploy | Cloud | |
| 50 | AzureKeyVault@2 | VaultSecrets@1 | Deploy | Cloud | |
| 51 | AzureMonitorAlerts@0 | MonitorAlertsConfigure@1 | Deploy | Dep | use `CloudCli@1` |
| 52 | AzurePowerShell@5 | CloudPowerShell@1 | Deploy | Cloud | |
| 53 | AzureSpringCloud@0 | SpringAppDeploy@1 | Deploy | Cloud | |
| 54 | AzureVmssDeployment@1 | ScaleSetDeploy@1 | Deploy | Cloud | |
| 55 | PackerBuild@1 | MachineImageBuild@1 | Deploy | Cloud | |
| 56 | AzurePolicyCheckGate@0 | PolicyComplianceGate@1 | Deploy | Cloud | agentless |
| 57 | Chef@1 | ChefDeploy@1 | Deploy | Dep | deprecated at source |
| 58 | ChefKnife@1 | ChefKnifeRun@1 | Deploy | Dep | deprecated at source |
| 59 | CopyFilesOverSSH@0 | SshFileCopy@1 | Deploy | Gated | |
| 60 | KubernetesManifest@1 | K8sManifest@1 | Deploy | T3 | |
| 61 | IISWebAppDeploymentOnMachineGroup@0 | IISSiteDeploy@1 | Deploy | T1 | + backup extension |
| 62 | IISWebAppDeployment@1 | IISRemoteDeploy@1 | Deploy | Gated | deprecated at source |
| 63 | IISWebAppManagementOnMachineGroup@0 | IISSiteManage@1 | Deploy | T1 | + restore-backup extension |
| 64 | InvokeRESTAPI@1 | HttpRequest@1 | Deploy | T1 | + agent-side extension |
| 65 | ManualIntervention@8 | ManualPause@1 | Deploy | T3 | agentless |
| 66 | ManualValidation@1 | ManualApproval@1 | Deploy | T1 | agentless |
| 67 | MysqlDeploymentOnMachineGroup@1 | MySqlScriptRun@1 | Deploy | T3 | |
| 68 | HelmDeploy@1 | HelmRun@1 | Deploy | T3 | |
| 69 | Kubernetes@1 | KubectlRun@1 | Deploy | T3 | |
| 70 | PowerShellOnTargetMachines@3 | RemotePowerShell@1 | Deploy | Gated | |
| 71 | ServiceFabricDeploy@1 | ClusterAppDeploy@1 | Deploy | Cloud | |
| 72 | ServiceFabricComposeDeploy@0 | ClusterComposeDeploy@1 | Deploy | Cloud | |
| 73 | SqlDacpacDeploymentOnMachineGroup@0 | SqlDacpacDeploy@1 | Deploy | T2 | |
| 74 | SqlServerDacpacDeployment@1 | SqlRemoteDacpacDeploy@1 | Deploy | Gated | deprecated at source |
| 75 | SSH@0 | SshCommand@1 | Deploy | Gated | |
| 76 | WindowsMachineFileCopy@2 | RemoteWindowsFileCopy@1 | Deploy | Gated | |
| 77 | CargoAuthenticate@0 | CargoFeedAuth@1 | Package | T3 | |
| 78 | GradleAuthenticate@0 | GradleFeedAuth@1 | Package | T3 | |
| 79 | MavenAuthenticate@0 | MavenFeedAuth@1 | Package | T3 | |
| 80 | npmAuthenticate@0 | NpmFeedAuth@1 | Package | T2 | |
| 81 | NuGetAuthenticate@1 | NuGetFeedAuth@1 | Package | T2 | |
| 82 | PipAuthenticate@1 | PipFeedAuth@1 | Package | T3 | |
| 83 | TwineAuthenticate@1 | TwineFeedAuth@1 | Package | T3 | |
| 84 | CocoaPods@0 | PodInstall@1 | Package | T3 | |
| 85 | CondaEnvironment@1 | CondaEnv@1 | Package | Dep | |
| 86 | DownloadGithubNpmPackage@1 | GitHostNpmDownload@1 | Package | Dep | use `NpmCli@1` |
| 87 | Npm@1 | NpmCli@1 | Package | T2 | |
| 88 | NuGetCommand@2 | NuGetCli@1 | Package | T2 | |
| 89 | NuGet@0 | NuGetCli@1 | Package | T2 | check the command: NuGetCli@1 reads `arguments` only with `command: custom`, where it holds the whole nuget command line |
| 90 | NuGetInstaller@0 | NuGetCli@1 | Package | T2 | check the restore inputs: restoreMode, nuGetRestoreArgs, nuGetVersion and nuGetPath have no input in NuGetCli@1 (InstallNuGet@1 puts nuget on PATH), and nugetConfigPath needs feedsToUse: config |
| 91 | NuGetRestore@1 | NuGetPackageRestore@1 | Package | Dep | use `NuGetCli@1` |
| 92 | NuGetPackager@0 | NuGetPack@1 | Package | Dep | use `NuGetCli@1` |
| 93 | NuGetPublisher@0 | NuGetPush@1 | Package | Dep | use `NuGetCli@1` |
| 94 | PyPIPublisher@0 | PythonPackagePublish@1 | Package | Dep | deprecated at source |
| 95 | UniversalPackages@1 | GenericPackages@1 | Package | Svc | needs package feeds |
| 96 | AppCenterTest@1 | MobileAppTest@1 | Test | Cloud | |
| 97 | VSMobileCenterTest@0 | MobileAppTest@1 | Test | Cloud | |
| 98 | AzureLoadTest@1 | LoadTestRun@1 | Test | Cloud | |
| 99 | AzureTestPlan@0 | TestPlanRun@1 | Test | Svc | needs test plans |
| 100 | ContainerStructureTest@0 | ImageStructureTest@1 | Test | T3 | |
| 101 | PublishCodeCoverageResults@2 | CoveragePublish@1 | Test | T2 | |
| 102 | PublishTestResults@2 | TestResultsPublish@1 | Test | T2 | |
| 103 | RunVisualStudioTestsusingTestAgent@1 | RemoteTestAgentRun@1 | Test | Dep | remote login; use `TestPlatformRun@1` |
| 104 | DeployVisualStudioTestAgent@2 | RemoteTestAgentDeploy@1 | Test | Dep | remote login |
| 105 | VSTest@3 | TestPlatformRun@1 | Test | T2 | |
| 106 | DotNetCoreInstaller@1 | InstallDotNet@1 | Tool | T2 | |
| 107 | DockerInstaller@0 | InstallDocker@1 | Tool | T3 | |
| 108 | DuffleInstaller@0 | InstallDuffle@1 | Tool | Dep | |
| 109 | GoTool@0 | InstallGo@1 | Tool | T2 | |
| 110 | HelmInstaller@1 | InstallHelm@1 | Tool | T3 | |
| 111 | FuncToolsInstaller@0 | InstallFunctionTools@1 | Tool | Cloud | |
| 112 | JavaToolInstaller@1 | InstallJava@1 | Tool | T2 | |
| 113 | KubectlInstaller@0 | InstallKubectl@1 | Tool | T3 | |
| 114 | KubeloginInstaller@0 | InstallKubelogin@1 | Tool | Cloud | |
| 115 | NuGetToolInstaller@1 | InstallNuGet@1 | Tool | T2 | |
| 116 | UseDotNet@2 | InstallDotNet@1 | Tool | T2 | |
| 117 | UseNode@1 | InstallNode@1 | Tool | T2 | |
| 118 | NodeTool@0 | InstallNode@1 | Tool | T2 | |
| 119 | UsePythonVersion@0 | InstallPython@1 | Tool | T2 | |
| 120 | UseRubyVersion@0 | InstallRuby@1 | Tool | T3 | |
| 121 | VisualStudioTestPlatformInstaller@1 | InstallTestPlatform@1 | Tool | T2 | |
| 122 | AdvancedSecurity-Dependency-Scanning@1 | DependencyScan@1 | Utility | Svc | needs the code-scanning store |
| 123 | ArchiveFiles@2 | FileArchive@1 | Utility | T1 | |
| 124 | ExtractFiles@1 | FileExtract@1 | Utility | T1 | |
| 125 | CopyFiles@2 | FileCopy@1 | Utility | T1 | |
| 126 | DeleteFiles@1 | FileDelete@1 | Utility | T1 | |
| 127 | FileTransform@2 | ConfigTransform@1 | Utility | T1 | |
| 128 | DecryptFile@1 | FileDecrypt@1 | Utility | T2 | |
| 129 | AzureNLBManagement@1 | LoadBalancerMembership@1 | Utility | Dep | deprecated at source |
| 130 | AzureStaticWebApp@0 | StaticSiteDeploy@1 | Utility | Cloud | |
| 131 | Bash@3 | BashScript@1 | Utility | T1 | |
| 132 | BatchScript@1 | CmdScript@1 | Utility | T3 | |
| 133 | CmdLine@2 | CommandLine@1 | Utility | T1 | |
| 134 | PowerShell@2 | PowerShellScript@1 | Utility | T1 | |
| 135 | PythonScript@0 | PythonRun@1 | Utility | T1 | |
| 136 | ShellScript@2 | BashScript@1 | Utility | T1 | check the working folder: BashScript@1 starts in `workingDirectory` (default `$(Build.SourcesDirectory)`), not in the script folder, and has no disableAutoCwd |
| 137 | Cache@2 | PipelineCache@1 | Utility | T1 | |
| 138 | CacheBeta@1 | PipelineCache@1 | Utility | T1 | check cacheHitVar: a hit on a restoreKeys prefix sets it to `inexact`, not `true` |
| 139 | CopyPublishBuildArtifacts@1 | ArtifactCopyPublish@1 | Utility | Dep | use `FileCopy@1` then `ArtifactPublish@1` |
| 140 | cURLUploader@2 | CurlUpload@1 | Utility | T3 | |
| 141 | FtpUpload@2 | FtpTransfer@1 | Utility | T3 | |
| 142 | Delay@1 | Wait@1 | Utility | T1 | agentless |
| 143 | DownloadFileshareArtifacts@1 | ShareArtifactDownload@1 | Utility | T3 | |
| 144 | DownloadBuildArtifacts@1 | BuildArtifactDownload@1 | Utility | T2 | same store as ArtifactDownload |
| 145 | DownloadPipelineArtifact@2 | ArtifactDownload@1 | Utility | T1 | |
| 146 | DownloadPackage@1 | PackageDownload@1 | Utility | Svc | needs package feeds |
| 147 | DownloadSecureFile@1 | SecureFileDownload@1 | Utility | T1 | |
| 148 | DownloadGitHubRelease@0 | ReleaseAssetDownload@1 | Utility | T3 | |
| 149 | GitHubComment@0 | PullRequestComment@1 | Utility | T3 | |
| 150 | GitHubRelease@1 | GitReleaseManage@1 | Utility | T3 | |
| 151 | InstallAppleCertificate@2 | InstallSigningCertificate@1 | Utility | T3 | |
| 152 | InstallAppleProvisioningProfile@1 | InstallProvisioningProfile@1 | Utility | T3 | |
| 153 | InstallSSHKey@0 | SshKeySetup@1 | Utility | T3 | |
| 154 | NodeTaskRunnerInstaller@0 | InstallTaskNodeRunner@1 | Utility | Dep | |
| 155 | Notation@0 | ImageSign@1 | Utility | T3 | |
| 156 | AzureFunction@2 | FunctionInvoke@1 | Utility | Cloud | agentless |
| 157 | JenkinsDownloadArtifacts@2 | ExternalJobArtifactDownload@1 | Utility | T3 | external CI server |
| 158 | PublishBuildArtifacts@1 | BuildArtifactPublish@1 | Utility | T2 | same store as ArtifactPublish |
| 159 | PublishPipelineArtifact@1 | ArtifactPublish@1 | Utility | T1 | |
| 160 | PublishPipelineMetadata@0 | RunMetadataPublish@1 | Utility | Svc | needs the run-metadata store |
| 161 | PublishToAzureServiceBus@2 | MessageBusPublish@1 | Utility | Cloud | agentless |
| 162 | AzureMonitor@1 | MonitorAlertGate@1 | Utility | Cloud | agentless |
| 163 | queryWorkItems@0 | WorkItemQueryGate@1 | Utility | Svc | agentless; needs work items |
| 164 | ReviewApp@0 | ReviewAppResource@1 | Utility | Svc | needs environment review resources |
| 165 | ServiceFabricPowerShell@1 | ClusterPowerShell@1 | Utility | Cloud | |
| 166 | ServiceFabricUpdateAppVersions@1 | ClusterAppVersionUpdate@1 | Utility | Cloud | |
| 167 | ServiceFabricUpdateManifests@2 | ClusterManifestUpdate@1 | Utility | Cloud | |
