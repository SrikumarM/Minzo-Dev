# Task catalogue

> Status: implemented in v1, which runs the 20 T1 tasks. A pipeline's tasks are checked against
> this catalogue when it compiles; any other tier is a compile error. `Wait@1` runs in
> `pool: server` jobs since milestone M7. Since M8 the agent runs `CommandLine@1`, `BashScript@1`, `PowerShellScript@1` and `PythonRun@1`, and the
> shorthands that compile to them. `ManualApproval@1` runs in `pool: server` since M10, and the agent
> runs `SecureFileDownload@1` since M11. Since M12 every T1 task runs: the agent runs the file,
> config, cache, container, HTTP and IIS tasks, and `HttpRequest@1` also runs in `pool: server`.

This page lists every task in the catalogue, how a pipeline calls a task, and which
YAML shorthands turn into which task. Every task has its own reference page.

## Calling a task

A step calls a task by name and major version, and passes its settings under `inputs`:

```yaml
steps:
  - task: FileCopy@1
    displayName: Stage site files
    name: stage
    inputs:
      SourceFolder: $(Build.SourcesDirectory)/site
      Contents: |
        **
        !**/*.map
      TargetFolder: $(Build.ArtifactStagingDirectory)/site
```

Rules:
- Every task in the catalogue starts at version `@1`. `Name@1` resolves, at compile time, to
  the highest `1.x.y` the server has. That exact version is pinned in the run's plan.
- Input names follow each task page exactly (they are cloned from the source catalogue, casing
  included). They match case-insensitively, so `SourceFolder` and `sourceFolder` are the same input.
- `$(var)` macros in input values expand on the agent just before the step runs. In a
  `pool: server` job they expand in the server, with the job's variables.
- A task name the registry does not know is a compile error, with a did-you-mean suggestion.
- An input that a task page marks as required, or required under a condition ("When
  `action` = `Run a specific service`"), is a compile error when it is missing or empty and has
  no default. The compiler checks a condition only when the inputs it reads are literal values: a condition
  that reads a `$(var)` value is left to the task at run time. The message names the
  condition, for example "task 'ComposeServices' needs input 'serviceName' when action = Run a
  specific service".
- A value a task page lists as not supported is a compile error, and so is leaving out an
  input whose default is such a value when the input applies to the step, for example
  `HelmRun@1` without `connectionType` (default `Cloud`) for a command that reaches the cluster.
- Some tasks add demands to their job, listed under "Automatic demands" on their page: `bash`
  for `BashScript@1`, `docker` for `ContainerImage@1` and `ComposeServices@1`, and
  `Agent.OS -equals Windows` for the IIS tasks. The server adds them to each dispatch that any
  agent of the pool may claim; a dispatch pinned to one deployment target gets none, so a
  wrong target fails at the step instead of waiting. A demand that would depend on an input
  value or on the agent's platform, such as `pwsh`, is not added
  ([TD-74](../tech-debt.md#register)).
- The step keys that every step accepts (`displayName`, `name`, `condition`,
  `continueOnError`, `enabled`, `env`, `timeoutInMinutes`, `retryCountOnTaskFailure`,
  `target`) work with every task. See [../yaml-reference.md](../yaml-reference.md).
- Secrets never reach a task's environment on their own. Map them in the step's `env:`.

### Output variables

Some tasks set output variables. Give the step a `name:` and read the output later in the same
job as `$(<stepName>.<output>)`. For example, a `SecureFileDownload@1` step named `cert`
exposes `$(cert.secureFilePath)`.

Script steps can set their own outputs with the `##ci[task.setvariable ...;isOutput=true]`
logging command. See [../logging-commands.md](../logging-commands.md).

## Shorthands

Every YAML shorthand compiles to a task, so there is one execution path for all steps.

| Shorthand | Compiles to |
|---|---|
| `script` | `CommandLine@1` (bash on Linux, cmd on Windows) |
| `bash` | `BashScript@1` |
| `pwsh` | `PowerShellScript@1` with `pwsh: true` |
| `powershell` | `PowerShellScript@1` (Windows PowerShell 5.1 on Windows, pwsh elsewhere) |
| `publish` + `artifact` | `ArtifactPublish@1` |
| `download` + `artifact` + `patterns` | `ArtifactDownload@1` |
| `checkout` | native checkout (not a task) |
| `task: Name@1` + `inputs` | the named task |
| `template: steps.yml[@alias]` + `parameters` | expanded inline at compile time |

`script` and `bash` also accept `workingDirectory` and `failOnStderr`. `pwsh` and `powershell`
accept those two plus `errorActionPreference` (default `stop`) and `ignoreLASTEXITCODE`. The
shorthand passes these to the task as inputs.

## Tiers

Every task below has a full reference page now. The tier decides when it is implemented.

| Tier | Meaning | Tasks |
|---|---|---|
| T1 | v1 | 20 |
| T2 | after the v1 core | 24 |
| T3 | built after v1 | 40 |
| Cloud | provider-pluggable via a `cloud` connection; backlog | 40 |
| Svc | needs a platform service that does not exist yet (feeds, test plans, symbols, code scanning, work items); backlog | 11 |
| Gated | logs in to remote machines; built after v1 (batch Gated), and rejected unless an admin sets `CI_ALLOW_REMOTE_LOGIN_TASKS=true` | 6 |
| Dep | deprecated at the source; spec only, not planned | 26 |

A task ships once it is built, whatever its tier: it then has a manifest and the agent or the
server runs it ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)). Using a task that has
not shipped is a compile error: "task not implemented yet". Every T2 task is built, in six
batches:

- T2-1: `BuildArtifactPublish@1`, `BuildArtifactDownload@1`, `FileDecrypt@1`.
- T2-2: the installers `InstallGo@1`, `InstallNode@1`, `InstallPython@1`, `InstallJava@1`,
  `InstallDotNet@1`, `InstallNuGet@1` and `InstallTestPlatform@1`, which share the agent's tool
  cache ([agents.md](../agents.md#tool-cache)).
- T2-3: `GoCli@1`, `MavenBuild@1`, `GradleBuild@1`, `MsBuildRun@1`, `SolutionBuild@1`, with the
  `maven`, `msbuild`, `visualstudio` and `sqlpackage` capabilities.
- T2-4: `NpmCli@1`, `NpmFeedAuth@1`, `NuGetCli@1`, `NuGetFeedAuth@1`, `DotNetCli@1`, over the
  `package-feed` connection kind.
- T2-5: `TestResultsPublish@1`, `CoveragePublish@1`, `TestPlatformRun@1`, over the test-results
  store and the run page's **Tests** tab.
- T2-6: `SqlDacpacDeploy@1`.

Tier 3 is built the same way. These batches are built:

- T3-1: `CmdScript@1`, `ShScript@1`, `CMakeBuild@1`, `AntBuild@1`, `GruntRun@1`, `GulpRun@1`,
  `CurlUpload@1`, `FtpTransfer@1`, `SshKeySetup@1`, `MySqlScriptRun@1` on the agent, with the
  `cmd`, `cmake` and `ant` capabilities, and `ManualPause@1` in the server, over the manual
  approval path.
- T3-2: `KubectlRun@1`, `HelmRun@1` and `K8sManifest@1`, over a new `kubernetes` connection
  kind: a cluster's kubeconfig, or its API server URL with a token; `ImageBuild@1` and
  `ImageStructureTest@1` over the `registry` connection kind; and the installers
  `InstallDocker@1`, `InstallHelm@1`, `InstallKubectl@1` and `InstallRuby@1` in the tool cache.
- T3-3: `MavenFeedAuth@1`, `GradleFeedAuth@1`, `PipFeedAuth@1`, `TwineFeedAuth@1`,
  `CargoFeedAuth@1`, over the `package-feed` connection kind, and `PodInstall@1`, with the `pod`
  capability.
- T3-4: `PullRequestComment@1`, `GitReleaseManage@1` and `ReleaseAssetDownload@1`, which call
  the git host's API from the agent over a `git` connection that neither polls nor reports
  status.
- T3-5: `ShareArtifactDownload@1`, `ApkSign@1`, `ImageSign@1` (`install` and `verify`),
  `CodeQualityPrepare@1`, `CodeQualityAnalyze@1`, `CodeQualityPublish@1`, `ExternalJobQueue@1` and
  `ExternalJobArtifactDownload@1`, over the `generic` connection kind.
- macOS: `XcodeBuild@1`, `InstallSigningCertificate@1` and `InstallProvisioningProfile@1`, with
  macOS agent support and the `xcode` capability ([agents.md](../agents.md#macos-install)).
  They are not yet run on a real Mac ([TD-212](../tech-debt.md#register)).
- Gated: `SshCommand@1` and `SshFileCopy@1` over a new `ssh` connection kind, and
  `RemotePowerShell@1`, `RemoteWindowsFileCopy@1`, `IISRemoteDeploy@1` and
  `SqlRemoteDacpacDeploy@1` over PowerShell remoting on Windows agents. The server rejects them
  unless an admin sets `CI_ALLOW_REMOTE_LOGIN_TASKS=true`.

Some inputs of these tasks are still compile errors; each page says which and why.

## Catalogue

### Utility

| Task | Tier | Purpose |
|---|---|---|
| [`ArtifactDownload@1`](ArtifactDownload.md) | T1 | Downloads artifacts from the current run, from a pipeline resource, or from a chosen run of another pipeline, and checks each one against its stored sha256. |
| [`ArtifactPublish@1`](ArtifactPublish.md) | T1 | Uploads a file or folder from the agent to the platform's object storage as a named artifact of the current run. |
| [`BashScript@1`](BashScript.md) | T1 | Runs a bash script, inline or from a file, on Linux agents and on Windows agents that have bash. |
| [`CommandLine@1`](CommandLine.md) | T1 | Runs an inline script with the agent's default command shell: bash on Linux, `cmd.exe` on Windows. |
| [`ConfigTransform@1`](ConfigTransform.md) | T1 | Writes pipeline variable values into JSON and XML config files, and applies XDT transform files to XML configs. |
| [`FileArchive@1`](FileArchive.md) | T1 | Packs a folder or a single file into one archive file. |
| [`FileCopy@1`](FileCopy.md) | T1 | Copies the files under a source folder that match a set of glob patterns into a target folder. |
| [`FileDelete@1`](FileDelete.md) | T1 | Deletes the files and folders under a source folder that match a set of glob patterns. |
| [`FileExtract@1`](FileExtract.md) | T1 | Extracts every archive that matches a set of patterns into one destination folder. |
| [`PipelineCache@1`](PipelineCache.md) | T1 | Restores a folder, such as a package cache, from object storage by key, and saves it under that key when there was no exact hit. |
| [`PowerShellScript@1`](PowerShellScript.md) | T1 | Runs a PowerShell script, inline or from a file, with Windows PowerShell or with pwsh. |
| [`PythonRun@1`](PythonRun.md) | T1 | Runs a Python script, inline or from a file, with a Python interpreter on the agent. |
| [`SecureFileDownload@1`](SecureFileDownload.md) | T1 | Downloads a file from the secure-files library into the agent's temp folder and gives its path to later steps. |
| [`Wait@1`](Wait.md) | T1 | Pauses a server job for a set number of minutes without holding an agent. |
| [`BuildArtifactDownload@1`](BuildArtifactDownload.md) | T2 | Downloads artifacts of this run or of another pipeline's run, with the older input set and folder layout that some pipelines expect. |
| [`BuildArtifactPublish@1`](BuildArtifactPublish.md) | T2 | Uploads a file or folder as a named artifact of the current run, with the input names of the older build-artifact publish task. |
| [`FileDecrypt@1`](FileDecrypt.md) | T2 | Decrypts a file that was encrypted with `openssl enc` and a passphrase, so a repository can keep a secret file, such as a signing key or a config, in encrypted form. |
| [`CmdScript@1`](CmdScript.md) | T3 | Runs a Windows `.cmd` or `.bat` file with `cmd.exe`. |
| [`CurlUpload@1`](CurlUpload.md) | T3 | Uploads files with `curl`, over any protocol `curl` supports for uploads, such as FTP, FTPS, SFTP, SCP, HTTP and HTTPS. |
| [`ExternalJobArtifactDownload@1`](ExternalJobArtifactDownload.md) | T3 | Downloads the artifacts that a job on an external CI server produced, into a folder on the agent. |
| [`FtpTransfer@1`](FtpTransfer.md) | T3 | Uploads files that match patterns to an FTP server, over plain FTP or FTPS. |
| [`GitReleaseManage@1`](GitReleaseManage.md) | T3 | Creates, edits or deletes a release on the git host. |
| [`ImageSign@1`](ImageSign.md) | T3 | Signs and verifies container images with the Notary Project signing CLI. |
| [`InstallProvisioningProfile@1`](InstallProvisioningProfile.md) | T3 | Installs an Apple provisioning profile on a macOS build agent, so that Xcode can sign iOS/macOS apps with it. |
| [`InstallSigningCertificate@1`](InstallSigningCertificate.md) | T3 | Imports an Apple code-signing certificate into a keychain on a macOS build agent, so that later Xcode steps can sign iOS/macOS apps. |
| [`PullRequestComment@1`](PullRequestComment.md) | T3 | Writes a comment on a pull request or an issue on the git host, for example a test summary or a link to a preview environment. |
| [`ReleaseAssetDownload@1`](ReleaseAssetDownload.md) | T3 | Downloads the assets attached to a release on the git host, such as installers or binaries that another repository publishes. |
| [`ShScript@1`](ShScript.md) | T3 | Runs a shell script file from the workspace with bash, with the script's own folder as the default working directory. |
| [`ShareArtifactDownload@1`](ShareArtifactDownload.md) | T3 | Copies an artifact that an earlier process left on a file share, such as `\\fileserver\drop`, onto the agent. |
| [`SshKeySetup@1`](SshKeySetup.md) | T3 | Makes an SSH private key from the secure-files library available to the rest of the job, for git over SSH and other ssh tooling on the agent. |
| [`ClusterAppVersionUpdate@1`](ClusterAppVersionUpdate.md) | Cloud | Updates the application and service versions in the manifest files of a packaged application for a cloud cluster service. |
| [`ClusterManifestUpdate@1`](ClusterManifestUpdate.md) | Cloud | Updates parts of the application and service manifests in a packaged application for a cloud cluster service. |
| [`ClusterPowerShell@1`](ClusterPowerShell.md) | Cloud | Runs a PowerShell script in a session that is already connected to a cluster on a cloud cluster service. |
| [`FunctionInvoke@1`](FunctionInvoke.md) | Cloud | Calls an HTTP-triggered function on a cloud function service from a server job, and decides the step's result from the reply or from a callback. |
| [`MessageBusPublish@1`](MessageBusPublish.md) | Cloud | Sends one message to a queue on a cloud message bus from a server job. |
| [`MonitorAlertGate@1`](MonitorAlertGate.md) | Cloud | Queries the monitoring alerts of a cloud resource group from a server job. |
| [`StaticSiteDeploy@1`](StaticSiteDeploy.md) | Cloud | Builds a static web front end, and optionally its serverless API, then uploads both to a cloud static-site hosting service. |
| [`DependencyScan@1`](DependencyScan.md) | Svc | Scans the open-source packages that the repository depends on, directly and through other packages, for known vulnerabilities. |
| [`PackageDownload@1`](PackageDownload.md) | Svc | Downloads one version of a package from a platform package feed onto the agent, and unpacks it when asked. |
| [`ReviewAppResource@1`](ReviewAppResource.md) | Svc | Creates a review resource in an environment, cloned from an existing resource of that environment, so that a deployment job can deploy a pull request to its own target. |
| [`RunMetadataPublish@1`](RunMetadataPublish.md) | Svc | Records the metadata of the current run in the run-metadata store, so that a later check can judge an artifact by the evidence of the run that built it. |
| [`WorkItemQueryGate@1`](WorkItemQueryGate.md) | Svc | Runs a saved work-item query from a server job and checks the number of items it returns. |
| [`ArtifactCopyPublish@1`](ArtifactCopyPublish.md) | Dep | Copies matching files into the staging folder, then publishes them in one step: either to the platform's artifact store or to a file share. |
| [`InstallTaskNodeRunner@1`](InstallTaskNodeRunner.md) | Dep | At the source, this task installs an older Node.js runtime that the agent then uses to run JavaScript tasks written for that runtime. |
| [`LoadBalancerMembership@1`](LoadBalancerMembership.md) | Dep | Takes the machine the job runs on out of a cloud load balancer's back-end pool, or puts it back. |
| [`PipelineCacheLegacy@1`](PipelineCacheLegacy.md) | Dep | The earlier form of the key-based cache. |

### Build

| Task | Tier | Purpose |
|---|---|---|
| [`ComposeServices@1`](ComposeServices.md) | T1 | Wraps Docker Compose v2 (`docker compose`) to build, push, run, lock and combine multi-container applications described in compose files, or to run any other compose command. |
| [`ContainerImage@1`](ContainerImage.md) | T1 | Wraps the docker CLI to build, push, start and stop images and containers, and to log in to a registry through a registry connection. |
| [`DotNetCli@1`](DotNetCli.md) | T2 | Runs a `dotnet` CLI command on one or more projects or solutions: build, test, pack, publish, restore, run, push, or any other subcommand. |
| [`GoCli@1`](GoCli.md) | T2 | Runs a `go` command: `get`, `build`, `test`, or any other subcommand with your own arguments. |
| [`GradleBuild@1`](GradleBuild.md) | T2 | Runs Gradle tasks through the project's Gradle wrapper. |
| [`MavenBuild@1`](MavenBuild.md) | T2 | Runs Maven goals on a POM file. |
| [`MsBuildRun@1`](MsBuildRun.md) | T2 | Builds solutions or projects with MSBuild. |
| [`SolutionBuild@1`](SolutionBuild.md) | T2 | Builds solutions with the MSBuild that ships with a chosen Visual Studio version, and sets the `VisualStudioVersion` property to match. |
| [`AntBuild@1`](AntBuild.md) | T3 | Runs Apache Ant targets from a build file. |
| [`ApkSign@1`](ApkSign.md) | T3 | Signs Android APK files with `apksigner` and aligns them with `zipalign`. |
| [`CMakeBuild@1`](CMakeBuild.md) | T3 | Runs `cmake` with the arguments you give, in a build folder that the task creates when it does not exist. |
| [`CodeQualityAnalyze@1`](CodeQualityAnalyze.md) | T3 | Runs the SonarQube scanner set up by `CodeQualityPrepare@1` and uploads the analysis to the server. |
| [`CodeQualityPrepare@1`](CodeQualityPrepare.md) | T3 | Sets up a SonarQube analysis before the build. |
| [`CodeQualityPublish@1`](CodeQualityPublish.md) | T3 | Waits for the SonarQube server to finish processing this job's analyses, then logs each quality gate result and sets `CodeQuality.QualityGateStatus`. |
| [`ExternalJobQueue@1`](ExternalJobQueue.md) | T3 | Queues a job on an external CI server and, by default, streams its console output and waits for it to finish. |
| [`GruntRun@1`](GruntRun.md) | T3 | Runs Grunt tasks from a Gruntfile through the project's local `grunt-cli`. |
| [`GulpRun@1`](GulpRun.md) | T3 | Runs gulp tasks from a gulpfile. |
| [`ImageBuild@1`](ImageBuild.md) | T3 | Builds a container image from a Dockerfile and, when a registry connection is given, pushes it with every tag. |
| [`XcodeBuild@1`](XcodeBuild.md) | T3 | Runs `xcodebuild` to build, test or archive an Xcode workspace or project on macOS. |
| [`EdgeModules@1`](EdgeModules.md) | Cloud | Builds and pushes the module images of an IoT Edge solution, writes the deployment manifest, and deploys that manifest to one device or to a group of devices through the provider's IoT hub. |
| [`CodeScanAnalyze@1`](CodeScanAnalyze.md) | Svc | Finishes the CodeQL database that `CodeScanInit@1` started, runs the chosen queries, and sends the SARIF results to the code-scanning store. |
| [`CodeScanInit@1`](CodeScanInit.md) | Svc | Creates a CodeQL database for the job's sources before the build runs. |
| [`CodeScanPublish@1`](CodeScanPublish.md) | Svc | Collects SARIF files written by any code-scanning tool, merges them into one file, adds run and repository data, and sends the result to the code-scanning store. |
| [`SymbolsPublish@1`](SymbolsPublish.md) | Svc | Finds debug symbol files, writes source-server data into them so a debugger can fetch the exact sources, and publishes them to the platform's symbol store or to a file share. |
| [`AndroidEmulatorBuild@1`](AndroidEmulatorBuild.md) | Dep | Runs a Gradle build of an Android project, and can create, start and stop an Android Virtual Device (AVD) around it. |
| [`GitHostNuGetDownload@1`](GitHostNuGetDownload.md) | Dep | Downloads one NuGet package, at a set version, from the package registry of a git host such as GitHub, using the `dotnet` CLI. |
| [`IosPackage@1`](IosPackage.md) | Dep | Turns an `.app` from an earlier Xcode build into an `.ipa` file with `xcrun`. |

### Deploy

| Task | Tier | Purpose |
|---|---|---|
| [`HttpRequest@1`](HttpRequest.md) | T1 | Sends an HTTP request and decides success from the response, or waits for the called service to report back. |
| [`IISSiteDeploy@1`](IISSiteDeploy.md) | T1 | Deploys a zip package or a folder into a local IIS website or application, after taking a zip backup of what is there. |
| [`IISSiteManage@1`](IISSiteManage.md) | T1 | Creates and updates IIS websites, applications, virtual directories and app pools on the local machine. |
| [`ManualApproval@1`](ManualApproval.md) | T1 | Pauses a server job until a person approves or rejects it, for up to 30 days. |
| [`SqlDacpacDeploy@1`](SqlDacpacDeploy.md) | T2 | Deploys a DACPAC to a SQL Server database with `SqlPackage`, or runs a SQL file or inline SQL with `Invoke-Sqlcmd`. |
| [`HelmRun@1`](HelmRun.md) | T3 | Runs Helm commands against a Kubernetes cluster: install, upgrade, roll back and remove releases, and package and push charts. |
| [`K8sManifest@1`](K8sManifest.md) | T3 | Deploys Kubernetes manifests with kubectl and waits for the rollout. |
| [`KubectlRun@1`](KubectlRun.md) | T3 | Runs one kubectl command against a Kubernetes cluster, with the credentials taken from a connection. |
| [`ManualPause@1`](ManualPause.md) | T3 | Pauses a server job so that someone can do a manual step, then resume or reject the run. |
| [`MySqlScriptRun@1`](MySqlScriptRun.md) | T3 | Runs a MySQL script file or inline SQL against a MySQL server with the `mysql` client on the agent. |
| [`AppConfigExport@1`](AppConfigExport.md) | Cloud | Reads key-values from a hosted configuration store and sets them as pipeline variables for the steps that follow. |
| [`AppConfigImport@1`](AppConfigImport.md) | Cloud | Imports settings from a JSON, YAML or properties file into a hosted configuration store, with an optional prefix, label, content type and tags. |
| [`AppConfigSnapshot@1`](AppConfigSnapshot.md) | Cloud | Creates a named, read-only snapshot of selected key-values in a hosted configuration store. |
| [`CloudCli@1`](CloudCli.md) | Cloud | Signs the cloud provider's CLI in with a cloud connection, then runs a script that uses it: bash or pwsh on Linux, and PowerShell, pwsh or a batch file on Windows. |
| [`CloudFileCopy@1`](CloudFileCopy.md) | Cloud | Copies files from the agent to a blob container in cloud storage, or through that storage onto the cloud's Windows virtual machines. |
| [`CloudMySqlDeploy@1`](CloudMySqlDeploy.md) | Cloud | Runs a MySQL script, from a file or inline, against a managed MySQL server in the cloud. |
| [`CloudPowerShell@1`](CloudPowerShell.md) | Cloud | Signs the cloud provider's PowerShell module in with a cloud connection, then runs a PowerShell script, from a file or inline, in that session. |
| [`CloudServiceDeploy@1`](CloudServiceDeploy.md) | Cloud | Deploys a packaged cloud service, made of roles described by a service definition and a service configuration, to the provider's classic cloud-service hosting. |
| [`CloudSqlDacpacDeploy@1`](CloudSqlDacpacDeploy.md) | Cloud | Deploys a DACPAC to a managed SQL database in the cloud with `sqlpackage`, or runs SQL from a file or inline. |
| [`CloudWebAppDeploy@1`](CloudWebAppDeploy.md) | Cloud | Deploys a web, API, mobile or function app to a managed app-hosting service, on Windows, on Linux or as a container. |
| [`ClusterAppDeploy@1`](ClusterAppDeploy.md) | Cloud | Deploys or upgrades a Service Fabric application package on a cluster, with control over the upgrade mode and its health checks. |
| [`ClusterComposeDeploy@1`](ClusterComposeDeploy.md) | Cloud | Deploys a Docker Compose application to a Service Fabric cluster, with registry credentials for pulling its images. |
| [`ContainerAppDeploy@1`](ContainerAppDeploy.md) | Cloud | Builds an image from source when asked, pushes it to the cloud's container registry, and creates or updates a serverless container app with it. |
| [`FunctionAppContainerDeploy@1`](FunctionAppContainerDeploy.md) | Cloud | Points a container-based function app on a managed function service at a new image, and updates its settings. |
| [`FunctionAppDeploy@1`](FunctionAppDeploy.md) | Cloud | Deploys a package or folder to a function app on a managed function service, on Windows or Linux, and updates its settings. |
| [`FunctionOnKubernetesDeploy@1`](FunctionOnKubernetesDeploy.md) | Cloud | Builds a function project into a container image, pushes it to a registry, and deploys it to a Kubernetes cluster with event-driven scaling. |
| [`InfraModuleDeploy@1`](InfraModuleDeploy.md) | Cloud | Deploys an infrastructure module, written in a template language that compiles to the cloud's template format. |
| [`InfraTemplateDeploy@1`](InfraTemplateDeploy.md) | Cloud | Deploys an infrastructure template, with its parameters, to a cloud scope: a management group, a subscription or a resource group. |
| [`MachineImageBuild@1`](MachineImageBuild.md) | Cloud | Builds a machine image with Packer. |
| [`MobileAppDistribute@1`](MobileAppDistribute.md) | Cloud | Uploads a mobile or desktop app build to a hosted app-distribution service and releases it to tester groups or to a store. |
| [`PolicyComplianceGate@1`](PolicyComplianceGate.md) | Cloud | Checks whether cloud resources comply with the governance policies assigned to them. |
| [`ScaleSetDeploy@1`](ScaleSetDeploy.md) | Cloud | Updates a virtual machine scale set with a new OS disk image, and can set startup scripts that a script extension runs on each instance. |
| [`SpringAppDeploy@1`](SpringAppDeploy.md) | Cloud | Deploys a Java or .NET app, from a package, from source or from a container image, to a managed Spring app-hosting service. |
| [`VaultSecrets@1`](VaultSecrets.md) | Cloud | Downloads secrets from a cloud secret vault and sets them as secret variables, for the rest of the job or for the whole job. |
| [`WebAppContainerDeploy@1`](WebAppContainerDeploy.md) | Cloud | Points a container web app on a managed app-hosting service at a new image, or at a set of images from a Compose file, and updates its settings. |
| [`WebAppDeploy@1`](WebAppDeploy.md) | Cloud | Deploys a package or folder to a Windows or Linux web app on a managed app-hosting service. |
| [`WebAppManage@1`](WebAppManage.md) | Cloud | Runs one management operation on an app in a managed app-hosting service: swap slots, start, stop or restart the app, delete a slot, install site extensions, turn on availability monitoring, or start or stop its continuous background jobs. |
| [`WebAppSettings@1`](WebAppSettings.md) | Cloud | Sets app settings, general site settings and connection strings on an app, or on one of its slots, in a managed app-hosting service. |
| [`IISRemoteDeploy@1`](IISRemoteDeploy.md) | Gated | Deploys a Web Deploy package to IIS on a list of remote Windows machines over WinRM. |
| [`RemotePowerShell@1`](RemotePowerShell.md) | Gated | Runs a PowerShell script on a list of remote Windows machines through PowerShell remoting (WinRM), from one agent. |
| [`RemoteWindowsFileCopy@1`](RemoteWindowsFileCopy.md) | Gated | Copies a file or folder from the agent to a folder on a list of remote Windows machines, over SMB with `robocopy`. |
| [`SqlRemoteDacpacDeploy@1`](SqlRemoteDacpacDeploy.md) | Gated | Deploys a DACPAC to SQL Server through a list of remote Windows machines. |
| [`SshCommand@1`](SshCommand.md) | Gated | Runs shell commands, a script file or an inline script on a remote machine over SSH. |
| [`SshFileCopy@1`](SshFileCopy.md) | Gated | Copies files that match glob patterns from the agent to a folder on a remote machine, over SSH. |
| [`ChefDeploy@1`](ChefDeploy.md) | Dep | Rolls a release out through a Chef environment by changing attributes on the environment. |
| [`ChefKnifeRun@1`](ChefKnifeRun.md) | Dep | Runs a PowerShell script that calls `knife` against a Chef server. |
| [`InfraGroupDeploy@1`](InfraGroupDeploy.md) | Dep | Deploys an infrastructure template to a resource group, or starts, stops, restarts or deletes the virtual machines in a group. |
| [`MonitorAlertsConfigure@1`](MonitorAlertsConfigure.md) | Dep | Creates or updates metric alert rules on one cloud resource, and sets who is emailed when an alert fires. |
| [`WebAppPowerShellDeploy@1`](WebAppPowerShellDeploy.md) | Dep | Deploys a web deployment package to a web app through the classic (pre-resource-manager) cloud interface, using the provider's PowerShell module. |

### Package

| Task | Tier | Purpose |
|---|---|---|
| [`NpmCli@1`](NpmCli.md) | T2 | Runs `npm ci`, `npm install`, `npm publish` or any other npm command, with credentials for private registries taken from `package-feed` connections. |
| [`NpmFeedAuth@1`](NpmFeedAuth.md) | T2 | Adds credentials for private npm registries to an `.npmrc` file for the rest of the job. |
| [`NuGetCli@1`](NuGetCli.md) | T2 | Runs `nuget.exe` to restore packages, pack projects or `.nuspec` files, push packages, or run any other NuGet command. |
| [`NuGetFeedAuth@1`](NuGetFeedAuth.md) | T2 | Sets up NuGet tooling on the agent to authenticate against private NuGet feeds for the rest of the job. |
| [`CargoFeedAuth@1`](CargoFeedAuth.md) | T3 | Gives `cargo` the tokens it needs for the private registries named in a `config.toml` file. |
| [`GradleFeedAuth@1`](GradleFeedAuth.md) | T3 | Prepares Gradle builds in the job to authenticate against Maven-style feeds. |
| [`MavenFeedAuth@1`](MavenFeedAuth.md) | T3 | Adds `<server>` credentials for Maven feeds to the agent user's `settings.xml`, so later Maven steps in the job can resolve and deploy artifacts without a manual login. |
| [`PipFeedAuth@1`](PipFeedAuth.md) | T3 | Points `pip` at private Python package indexes for the rest of the job, with the credentials built into the index URLs. |
| [`PodInstall@1`](PodInstall.md) | T3 | Installs the CocoaPods dependencies of a Swift or Objective-C project by running `pod install`. |
| [`TwineFeedAuth@1`](TwineFeedAuth.md) | T3 | Writes a temporary `.pypirc` file with upload credentials for Python package indexes, and points the `PYPIRC_PATH` job variable at it. |
| [`GenericPackages@1`](GenericPackages.md) | Svc | Downloads or publishes a generic package: a named, versioned set of files of any type, kept in a platform package feed. |
| [`CondaEnv@1`](CondaEnv.md) | Dep | Creates or reuses a Conda environment, installs packages into it, and activates it for the later steps of the job. |
| [`GitHostNpmDownload@1`](GitHostNpmDownload.md) | Dep | Downloads one version of an npm package from the npm registry of a git host, through a `package-feed` connection, into a folder on the agent. |
| [`NuGetLegacy@1`](NuGetLegacy.md) | Dep | Runs one `nuget.exe` command, such as `restore`, `pack` or `push`, with free-form arguments. |
| [`NuGetPack@1`](NuGetPack.md) | Dep | Creates NuGet packages from `.csproj` or `.nuspec` files with `nuget pack`, and can stamp an automatic version on them. |
| [`NuGetPackageRestore@1`](NuGetPackageRestore.md) | Dep | Restores the NuGet packages of a solution before a build, from one chosen feed and nuget.org, or from the feeds in a `NuGet.config`. |
| [`NuGetPush@1`](NuGetPush.md) | Dep | Pushes `.nupkg` files to a NuGet feed with `nuget push`, using a chosen version of `nuget.exe`. |
| [`NuGetRestoreLegacy@1`](NuGetRestoreLegacy.md) | Dep | Restores the packages of a solution, or installs the packages listed in a `packages.config`, with a chosen version of `nuget.exe`. |
| [`PythonPackagePublish@1`](PythonPackagePublish.md) | Dep | Builds a source distribution of a Python package, and optionally a universal wheel, then uploads them to a package index with `twine`. |

### Test

| Task | Tier | Purpose |
|---|---|---|
| [`CoveragePublish@1`](CoveragePublish.md) | T2 | Collects code coverage reports from the test steps of a job, merges them, and publishes the result to the run. |
| [`TestPlatformRun@1`](TestPlatformRun.md) | T2 | Runs unit and functional tests with the .NET test platform console runner. |
| [`TestResultsPublish@1`](TestResultsPublish.md) | T2 | Reads test result files that a test runner wrote, in JUnit, NUnit, TRX, xUnit or CTest format, and publishes them as test runs in the run's Tests tab. |
| [`ImageStructureTest@1`](ImageStructureTest.md) | T3 | Pulls a container image from a registry and checks its structure with the open-source `container-structure-test` tool: command output, file existence, file contents and image metadata. |
| [`LoadTestRun@1`](LoadTestRun.md) | Cloud | Starts an Apache JMeter load test in a managed load-testing service, waits for it to finish, and fails the step when the test's pass/fail criteria are not met. |
| [`MobileAppTest@1`](MobileAppTest.md) | Cloud | Runs UI test suites against an Android `.apk` or iOS `.ipa` on real devices in a hosted device-test service. |
| [`TestPlanRun@1`](TestPlanRun.md) | Svc | Runs the test points of a test plan. |
| [`MobileAppTestLegacy@1`](MobileAppTestLegacy.md) | Dep | The earlier form of `MobileAppTest@1`: it prepares UI tests for a mobile app and runs them on devices in a hosted device-test service, through a `cloud` connection. |
| [`RemoteTestAgentDeploy@1`](RemoteTestAgentDeploy.md) | Dep | Installs and configures a test agent on remote Windows machines over WinRM, so that `RemoteTestAgentRun@1` can run tests on them. |
| [`RemoteTestAgentRun@1`](RemoteTestAgentRun.md) | Dep | Runs functional tests on remote Windows test machines through the test agents that `RemoteTestAgentDeploy@1` installed there. |

### Tool

| Task | Tier | Purpose |
|---|---|---|
| [`InstallDotNet@1`](InstallDotNet.md) | T2 | Installs a .NET SDK or runtime and puts it on `PATH` for the rest of the job. |
| [`InstallGo@1`](InstallGo.md) | T2 | Installs a Go toolchain version, adds it to `PATH`, and can set `GOPATH` and `GOBIN` for the rest of the job. |
| [`InstallJava@1`](InstallJava.md) | T2 | Makes a JDK available to the rest of the job and sets `JAVA_HOME`. |
| [`InstallNode@1`](InstallNode.md) | T2 | Installs a Node.js version, chosen by a version range or read from a version file such as `.nvmrc`, and puts it on `PATH` for the rest of the job. |
| [`InstallNuGet@1`](InstallNuGet.md) | T2 | Installs a version of the NuGet command-line client and puts it on `PATH`, so `NuGetCli@1` and script steps in the rest of the job use that version. |
| [`InstallPython@1`](InstallPython.md) | T2 | Selects a Python version from the agent's tool cache, downloading it first when it is missing, and can put it on `PATH` for the rest of the job. |
| [`InstallTestPlatform@1`](InstallTestPlatform.md) | T2 | Installs the .NET test platform package, the console test runner and its data collectors, so `TestPlatformRun@1` can run tests on an agent that has no IDE installed. |
| [`InstallDocker@1`](InstallDocker.md) | T3 | Puts a chosen version of the docker CLI on the agent, so later steps in the job, such as `ContainerImage@1`, use that client. |
| [`InstallHelm@1`](InstallHelm.md) | T3 | Installs a Helm client version and puts it on `PATH` for the rest of the job, ready for `HelmRun@1` or a script step. |
| [`InstallKubectl@1`](InstallKubectl.md) | T3 | Installs a kubectl client version and puts it on `PATH` for the rest of the job, ready for `KubectlRun@1` or a script step. |
| [`InstallRuby@1`](InstallRuby.md) | T3 | Selects a Ruby version from the agent's tool cache and can put it on `PATH` for the rest of the job. |
| [`InstallFunctionTools@1`](InstallFunctionTools.md) | Cloud | Installs the local command-line tools for a cloud provider's serverless function apps, so later steps can build, run and publish functions. |
| [`InstallKubelogin@1`](InstallKubelogin.md) | Cloud | Installs kubelogin, a kubectl credential plugin that gets cluster tokens from a cloud provider's identity service. |
| [`InstallDotNetLegacy@1`](InstallDotNetLegacy.md) | Dep | The older .NET installer. |
| [`InstallDuffle@1`](InstallDuffle.md) | Dep | Installs a version of Duffle, a command-line tool that builds and installs CNAB bundles, and puts it on `PATH` for the rest of the job. |
| [`InstallNodeLegacy@1`](InstallNodeLegacy.md) | Dep | The older Node.js installer. |

## Adding tasks

Teams that need a task outside this catalogue use a `script` step, or a plugin task (built after v1). See [../plugin-sdk.md](../plugin-sdk.md).

The source-to-platform name map and the renamed inputs live in [../migration/task-map.md](../migration/task-map.md) and [../migration/input-renames.md](../migration/input-renames.md).
