# Migrating from Azure Pipelines YAML

> Status: design specification (Phase A). **Planned post-v1** (deferred 2026-10-21, see [roadmap](../roadmap.md#post-v1-deferred-2026-10-21)). Not implemented yet.

`ci-migrate` is a one-time converter. It turns Azure Pipelines YAML files into the platform's `pipeline.yml` format and reports everything it cannot convert. This is the only document that names the source format. It does so only to say what the tool reads.

Azure, Azure DevOps and Azure Pipelines are trademarks of Microsoft. The platform is not affiliated with or endorsed by Microsoft. See [../TRADEMARKS.md](../TRADEMARKS.md).

Related: [../yaml-reference.md](../yaml-reference.md), [../variables.md](../variables.md), [../logging-commands.md](../logging-commands.md), [../tasks/README.md](../tasks/README.md), [../environments-and-approvals.md](../environments-and-approvals.md).

## Contents

- [What ci-migrate is](#what-ci-migrate-is)
- [Usage](#usage)
- [What it converts](#what-it-converts)
- [Mapping tables](#mapping-tables)
  - [Files](#files)
  - [Logging commands](#logging-commands)
  - [Escapes](#escapes)
  - [Variables](#variables)
  - [Agent.OS values](#agentos-values)
  - [Repository type and provider](#repository-type-and-provider)
  - [Tasks](#tasks)
  - [Dropped tasks](#dropped-tasks)
  - [Unsupported keys](#unsupported-keys)
- [Exit codes](#exit-codes)
- [Limitations](#limitations)
- [Worked example](#worked-example)
- [After conversion](#after-conversion)
- [Open items](#open-items)

## What ci-migrate is

- A separate Go module in `tools/migrate/`, built as the `ci-migrate` binary.
- The core engine knows only the platform's own names. All knowledge of the source format lives in this tool, so the engine never needs it.
- It runs offline on files. It does not call any server and does not read server-side configuration.
- It is tested with golden input and output pairs.

## Usage

```bash
ci-migrate convert -i azure-pipelines.yml -o pipeline.yml [--templates-dir ./templates]
```

| Flag | Meaning |
|---|---|
| `-i` | Input pipeline file |
| `-o` | Output file. Use `pipeline.yml`, the platform's default pipeline file name |
| `--templates-dir` | Folder of template files to convert as well, for example a checkout of the central template repository |

Convert an app repository and its template repository:

```bash
cd app-repo
ci-migrate convert -i azure-pipelines.yml -o pipeline.yml
echo "exit: $?"

cd ../templates-repo
ci-migrate convert -i pipelines/dotnet-iis.yml -o pipelines/dotnet-iis.yml --templates-dir .
```

Commit the output on a branch and review every `# TODO(ci-migrate):` line before you merge.

## What it converts

1. File names (`azure-pipelines.yml` to `pipeline.yml`).
2. Logging commands inside inline scripts (`##vso[` to `##ci[`), and the `%AZP25` escape to `%25`.
3. Predefined variable names, from the [variables table](#variables).
4. Task names and versions (`CopyFiles@2` to `CopyFiles@1`), with the per-task input renames.
5. `Agent.OS` comparisons (`Windows_NT` to `Windows`).
6. Repository `type`.

It reports, as `# TODO(ci-migrate):` comments:

- dropped tasks (cloud tasks, tasks that push into targets), each with a `script:` stub
- `vmImage` and other unsupported keys

When any TODO remains, the tool exits with code `2`.

## Mapping tables

### Files

| Source | Platform |
|---|---|
| `azure-pipelines.yml` | `pipeline.yml` (configurable per pipeline) |
| Template files (`*.yml` referenced by `template:`) | Same paths; content converted |

### Logging commands

| Source | Platform |
|---|---|
| `##vso[task.setvariable variable=x;isSecret=…;isOutput=…;isReadOnly=…]value` | `##ci[task.setvariable variable=x;isSecret=…;isOutput=…;isReadOnly=…]value` |
| `##vso[task.setsecret]value` | `##ci[task.setsecret]value` |
| `##vso[task.logissue type=error;…]msg` | `##ci[task.logissue type=error;…]msg` |
| `##vso[task.complete result=…]msg` | `##ci[task.complete result=…]msg` |
| `##vso[task.prependpath]path` | `##ci[task.prependpath]path` |
| `##vso[task.setprogress value=…]` | `##ci[task.setprogress value=…]` |
| `##vso[task.uploadfile]`, `task.addattachment`, `task.uploadsummary` | Same action under `##ci[` |
| `##vso[artifact.upload artifactname=…]` | `##ci[artifact.upload artifactname=…]` |
| `##vso[build.updatebuildnumber]`, `build.addbuildtag`, `build.uploadlog` | Same action under `##ci[` |
| `##[group]`, `##[endgroup]`, `##[section]`, `##[warning]`, `##[error]`, `##[debug]`, `##[command]` | Unchanged |

See [../logging-commands.md](../logging-commands.md).

### Escapes

| Character | Source | Platform |
|---|---|---|
| `%` | `%AZP25` | `%25` (plain percent-encoding) |
| `;` | `%3B` | `%3B` |
| `\r` | `%0D` | `%0D` |
| `\n` | `%0A` | `%0A` |
| `]` | `%5D` | `%5D` |

### Variables

| Source | Platform |
|---|---|
| `System.TeamFoundationCollectionUri` | `System.ServerUri` |
| `System.CollectionUri` | `System.ServerUri` |
| `System.TeamProject` | `System.Project` |
| `System.TeamProjectId` | `System.ProjectId` |

The tool rewrites the names in macros (`$(System.TeamProject)`), in expressions (`variables['System.TeamProject']`) and in inline scripts. Other predefined variables keep their names, for example `Build.BuildId`, `Build.SourceBranch`, `Agent.TempDirectory`. The full list is in [../variables.md](../variables.md).

### Agent.OS values

| Source value | Platform value |
|---|---|
| `Windows_NT` | `Windows` |
| `Linux` | `Linux` |
| `Darwin` | `Darwin` |

Rewritten in conditions (`eq(variables['Agent.OS'], 'Windows_NT')`) and in demands (`Agent.OS -equals Windows_NT`).

### Repository type and provider

| Source | Platform |
|---|---|
| `resources.repositories[].type: git` (Azure Repos) | `type: git` + `endpoint: <connection>`. The connection's kind (`ms-git-repos`) decides the provider |
| `resources.repositories[].type: github` | `type: github` + `endpoint: <connection>` |
| `Build.Repository.Provider` = `TfsGit` | `git` (or `github` / `gitlab`, set by the connection) |
| `pool.vmImage` | Not supported: there are no hosted agents. Reported as a TODO |

### Tasks

The tool matches tasks by name, for any major version, unless a version is shown. Input renames are per task and live in `tools/migrate`. Inputs are camelCase on the platform and matched case-insensitively, so most inputs need no rename.

Tier: **T1** is in v1. **T2** comes after the v1 core is stable. **T3** is backlog. A converted T2 or T3 task gives an "unknown task" compile error until that task ships.

Exact renames:

| Source | Platform | Tier |
|---|---|---|
| `PowerShell@2` | `PowerShell@1` | T1 |
| `AzurePowerShell@5` | `PowerShell@1` (credentials: TODO, use a connection and `env`) | T1 |
| `CopyFiles@2` | `CopyFiles@1` | T1 |
| `ArchiveFiles@2` | `Archive@1` | T1 |
| `ExtractFiles@1` | `Extract@1` | T1 |
| `PublishPipelineArtifact@1` | `PublishArtifact@1` | T1 |
| `DownloadPipelineArtifact@2` | `DownloadArtifact@1` | T1 |
| `InvokeRESTAPI@1` | `InvokeREST@1` | T1 |
| `IISWebAppDeploymentOnMachineGroup@0` | `IISWebAppDeploy@1` | T1 |
| `IISWebAppManagementOnMachineGroup@0` | `IISWebAppManage@1` | T1 |
| `DotNetCoreCLI@2` | `DotNet@1` | T2 |
| `UseDotNet@2` | `UseDotNet@1` | T2 |

By category:

**Utility**

| Source | Platform | Tier |
|---|---|---|
| `CmdLine`, `BatchScript` | `CmdLine@1` | T1 |
| `Bash`, `ShellScript` | `Bash@1` | T1 |
| `PowerShell`, `AzurePowerShell` | `PowerShell@1` | T1 |
| `PythonScript` | `Python@1` | T1 |
| `CopyFiles`, `DeleteFiles` | `CopyFiles@1`, `DeleteFiles@1` | T1 |
| `ArchiveFiles`, `ExtractFiles`, `FileTransform` | `Archive@1`, `Extract@1`, `FileTransform@1` | T1 |
| `PublishPipelineArtifact`, `PublishBuildArtifacts`, `CopyPublishBuildArtifacts` | `PublishArtifact@1` | T1 |
| `DownloadPipelineArtifact`, `DownloadBuildArtifacts`, `DownloadFileshareArtifacts` | `DownloadArtifact@1` | T1 |
| `DownloadSecureFile` | `DownloadSecureFile@1` | T1 |
| `Cache` | `Cache@1` | T1 |
| `Delay` | `Delay@1` | T1 |
| `DecryptFile` | `DecryptFile@1` | T2 |
| `cURLUploader`, `FtpUpload` | `HttpUpload@1`, `FtpUpload@1` | T3 |
| `GitHubRelease`, `GitHubComment`, `DownloadGitHubRelease` | `GitRelease@1` | T3 |
| `InstallSSHKey` | `InstallSshKey@1` | T3 |
| `InstallAppleCertificate`, `InstallAppleProvisioningProfile` | `InstallAppleCertificate@1`, `InstallProvisioningProfile@1` | T3 |
| `Notation` | `ImageSign@1` | T3 |

**Build**

| Source | Platform | Tier |
|---|---|---|
| `Docker`, `ContainerBuild` | `Docker@1` | T1 |
| `DockerCompose` | `DockerCompose@1` | T1 |
| `DotNetCoreCLI` | `DotNet@1` | T2 |
| `Go` | `Go@1` | T2 |
| `Gradle` | `Gradle@1` | T2 |
| `Maven` | `Maven@1` | T2 |
| `MSBuild`, `VSBuild` | `MSBuild@1` | T2 |
| `CMake` | `CMake@1` | T2 |
| `Ant` | `Ant@1` | T3 |
| `Xcode`, Xcode package | `Xcode@1` | T3 |
| `AndroidSigning` | `AndroidSigning@1` | T3 |

**Deploy**

| Source | Platform | Tier |
|---|---|---|
| `IISWebAppDeploymentOnMachineGroup` | `IISWebAppDeploy@1` | T1 |
| `IISWebAppManagementOnMachineGroup` | `IISWebAppManage@1` | T1 |
| `InvokeRESTAPI` | `InvokeREST@1` | T1 |
| `ManualValidation` | `ManualValidation@1` | T1 |
| `SqlDacpacDeploymentOnMachineGroup` | `SqlDacpacDeploy@1` (local `sqlpackage`) | T2 |
| `MysqlDeploymentOnMachineGroup` | `MySqlScript@1` | T3 |
| `KubernetesManifest`, `Kubernetes`, `HelmDeploy` | `Kubectl@1`, `Helm@1` (kubeconfig connection only) | T3 |

**Package**

| Source | Platform | Tier |
|---|---|---|
| `Npm` | `Npm@1` | T2 |
| `NuGetCommand`, NuGet restore, installer, packager and publisher tasks | `NuGet@1` (prefer `DotNet@1`) | T2 |
| Feed authenticate tasks (cargo, gradle, maven, npm, nuget, pip, twine) | `PackageFeedAuth@1` with `type:` | T3 |
| `CocoaPods` | `CocoaPods@1` | T3 |

**Test**

| Source | Platform | Tier |
|---|---|---|
| `PublishTestResults` | `PublishTestResults@1` | T2 |
| `PublishCodeCoverageResults` | `PublishCodeCoverage@1` | T2 |
| `ContainerStructureTest` | `ContainerStructureTest@1` | T3 |

**Tool installers**

| Source | Platform | Tier |
|---|---|---|
| `UseDotNet`, `DotNetCoreInstaller` | `UseDotNet@1` | T2 |
| `UseNode`, `NodeTool` | `UseNode@1` | T2 |
| `UsePythonVersion` | `UsePython@1` | T2 |
| `GoTool` | `UseGo@1` | T2 |
| `JavaToolInstaller` | `UseJava@1` | T2 |
| `UseRubyVersion`, `NuGetToolInstaller`, `DockerInstaller`, `HelmInstaller`, `KubectlInstaller` | `UseRuby@1`, `UseNuGet@1`, `UseDocker@1`, `UseHelm@1`, `UseKubectl@1` | T3 |

### Dropped tasks

These tasks have no platform equivalent. The tool replaces each one with a TODO comment and a `script:` stub.

| Source | Reason | Use instead |
|---|---|---|
| Every `Azure*` cloud task (CLI, resource templates, Bicep, web apps, functions, container apps, key vault, cloud databases, file copy, app configuration, monitor, policy, service bus) except `AzurePowerShell` | cloud | A `script` that uses a service connection or secret variables mapped through `env` |
| `SSH`, `CopyFilesOverSSH`, `WindowsMachineFileCopy`, `PowerShellOnTargetMachines`, IIS deploy over WinRM, remote DACPAC, remote test agent | push into targets | A `deployment` job on the target VM's own agent. See [../deployment-strategies.md](../deployment-strategies.md) |
| `ManualIntervention` | classic releases only | `ManualValidation@1`, or an environment `approval` check |
| `Grunt`, `gulp` | not needed | `script` |
| `VSTest` | IDE-branded test runner | `DotNet@1` with `command: test` |
| Code-scanning tasks, `PublishSymbols`, `UniversalPackages`, `DownloadPackage`, work-item query, test plans, load testing, review app, dependency scanning | needs the source product's hosted services | `script`, or a plugin |
| `JenkinsQueueJob`, SonarQube tasks, `Chef`, `ChefKnife` | third-party product integration | A plugin task. See [../plugin-sdk.md](../plugin-sdk.md) |
| IoT Edge, Service Fabric, mobile distribution, cloud function and monitor tasks | cloud | `script` |
| `AndroidBuild`, `CondaEnvironment`, GitHub NuGet and npm package download | deprecated | `script` |
| `PyPIPublisher` | not needed | `script` with `twine`, plus `PackageFeedAuth@1` |
| `DuffleInstaller`, `FuncToolsInstaller`, `KubeloginInstaller`, `VisualStudioTestPlatformInstaller`, `NodeTaskRunnerInstaller` | deprecated, cloud, or not needed (node is bundled) | none |

What the tool emits for a dropped task (illustrative):

```yaml
  # TODO(ci-migrate): task AzureCLI@2 has no equivalent (cloud task, dropped).
  #   Replace it with a script that uses a service connection or secret variables mapped via env.
  #   Original inputs:
  #     azureSubscription: prod-subscription
  #     scriptType: pscore
  #     scriptLocation: inlineScript
  #     inlineScript: az webapp restart --name app --resource-group rg
  - script: |
      echo "TODO(ci-migrate): replace AzureCLI@2"
      exit 1
    displayName: 'TODO(ci-migrate): replace AzureCLI@2'
```

### Unsupported keys

The platform rejects these with a precise compile error. The tool reports each one as a TODO.

| Key | Why | Instead |
|---|---|---|
| `pool.vmImage` | No hosted agents | `pool: <self-hosted pool name>` |
| `strategy.canary` | Not supported | `rolling` with a small `maxParallel` |
| `environment.resourceType: Kubernetes` | Not supported | `virtualMachine` resources, or `Kubectl@1` (T3) |
| `resources.builds`, `resources.packages`, `resources.webhooks` | Not supported | `resources.pipelines`, or a script |
| `checkout.lfs` | Not supported | A `script` step that runs git-lfs |
| Container jobs on Windows agents | Later milestone | A Linux agent with Docker |

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Converted cleanly. No TODO left |
| `2` | Converted, but manual work remains: at least one `# TODO(ci-migrate):` |
| other | TBD (proposed `1`: the input could not be read or parsed) |

Use the exit code in a batch script to list repositories that need attention:

```bash
for repo in */; do
  ( cd "$repo" && ci-migrate convert -i azure-pipelines.yml -o pipeline.yml ) || echo "manual work: $repo"
done
```

## Limitations

- **YAML only.** Classic build and release definitions made in the web UI are not converted.
- **Inline scripts only.** Logging commands inside script *files* (`.ps1`, `.sh`) are not rewritten. Find them yourself:

  ```bash
  grep -rn '##vso\[' --include='*.ps1' --include='*.sh' --include='*.psm1' .
  ```

- **No server configuration.** Service connections, environments, approvals and checks, variable groups, secure files, agent pools and branch policies live in server configuration. Recreate them on the platform. See [After conversion](#after-conversion).
- **No hosted agents.** Every `vmImage` needs a self-hosted pool.
- **Unsupported features stay unsupported**: canary, Kubernetes environment resources, `resources.builds|packages|webhooks`, `checkout.lfs`, Windows container jobs.
- **Tiers.** Tasks that map to T2 or T3 names do not compile until those tasks ship.
- **No compile check.** The tool rewrites text and structure. Queue a run to compile: errors come back as `422` diagnostics with `file:line:col`. See [../api/rest.md](../api/rest.md#errors).
- **Variables.** Only the names in the [variables table](#variables) are renamed. A variable with no platform equivalent is left as is.

## Worked example

Before: `azure-pipelines.yml`

```yaml
trigger:
  branches:
    include: [ main ]

pool:
  vmImage: windows-latest

variables:
  - group: web-secrets

resources:
  repositories:
    - repository: templates
      type: git
      name: Platform/devops-templates
      ref: refs/tags/v3.2.0

steps:
  - checkout: self
  - task: DotNetCoreCLI@2
    inputs:
      command: publish
      projects: src/App/App.csproj
      arguments: -c Release -o $(Build.ArtifactStagingDirectory)/site
  - task: PowerShell@2
    displayName: Stamp version
    inputs:
      targetType: inline
      script: |
        $v = "1.0.$(Build.BuildId)"
        Write-Host "##vso[task.setvariable variable=appVersion]$v"
        Write-Host "##vso[task.logissue type=warning]Built for $(System.TeamProject) with 100%AZP25 tests"
        Write-Host "Server: $(System.CollectionUri)"
  - task: ArchiveFiles@2
    inputs:
      rootFolderOrFile: $(Build.ArtifactStagingDirectory)/site
      includeRootFolder: false
      archiveType: zip
      archiveFile: $(Build.ArtifactStagingDirectory)/pkg/app.zip
  - task: PublishPipelineArtifact@1
    inputs:
      targetPath: $(Build.ArtifactStagingDirectory)/pkg
      artifact: drop
  - task: AzureCLI@2
    inputs:
      azureSubscription: prod-subscription
      scriptType: pscore
      scriptLocation: inlineScript
      inlineScript: az webapp restart --name app --resource-group rg
  - script: echo Windows build
    condition: eq(variables['Agent.OS'], 'Windows_NT')
```

Run:

```bash
$ ci-migrate convert -i azure-pipelines.yml -o pipeline.yml
$ echo $?
2
```

After: `pipeline.yml` (illustrative)

```yaml
# Converted by ci-migrate from azure-pipelines.yml. Review every TODO(ci-migrate) line.
trigger:
  branches:
    include: [ main ]

# TODO(ci-migrate): pool.vmImage is not supported (no hosted agents). Name a self-hosted pool.
#   Original: vmImage: windows-latest
pool:
  name: TODO-pool

variables:
  - group: web-secrets

resources:
  repositories:
    - repository: templates
      type: git
      name: Platform/devops-templates
      ref: refs/tags/v3.2.0
      # TODO(ci-migrate): set the service connection that hosts this repository.
      endpoint: TODO-connection

steps:
  - checkout: self
  - task: DotNet@1                      # tier 2
    inputs:
      command: publish
      projects: src/App/App.csproj
      arguments: -c Release -o $(Build.ArtifactStagingDirectory)/site
  - task: PowerShell@1
    displayName: Stamp version
    inputs:
      targetType: inline
      script: |
        $v = "1.0.$(Build.BuildId)"
        Write-Host "##ci[task.setvariable variable=appVersion]$v"
        Write-Host "##ci[task.logissue type=warning]Built for $(System.Project) with 100%25 tests"
        Write-Host "Server: $(System.ServerUri)"
  - task: Archive@1
    inputs:
      rootFolderOrFile: $(Build.ArtifactStagingDirectory)/site
      includeRootFolder: false
      archiveType: zip
      archiveFile: $(Build.ArtifactStagingDirectory)/pkg/app.zip
  - task: PublishArtifact@1
    inputs:
      targetPath: $(Build.ArtifactStagingDirectory)/pkg
      artifact: drop
  # TODO(ci-migrate): task AzureCLI@2 has no equivalent (cloud task, dropped).
  #   Replace it with a script that uses a service connection or secret variables mapped via env.
  #   Original inputs:
  #     azureSubscription: prod-subscription
  #     scriptType: pscore
  #     scriptLocation: inlineScript
  #     inlineScript: az webapp restart --name app --resource-group rg
  - script: |
      echo "TODO(ci-migrate): replace AzureCLI@2"
      exit 1
    displayName: 'TODO(ci-migrate): replace AzureCLI@2'
  - script: echo Windows build
    condition: eq(variables['Agent.OS'], 'Windows')
```

What changed:

| Line | Change |
|---|---|
| `pool.vmImage` | Reported; placeholder pool |
| `resources.repositories[templates]` | `endpoint` placeholder added |
| `DotNetCoreCLI@2` | `DotNet@1` (tier 2) |
| `PowerShell@2` | `PowerShell@1`; `##vso[` to `##ci[`; `%AZP25` to `%25`; `System.TeamProject` to `System.Project`; `System.CollectionUri` to `System.ServerUri` |
| `ArchiveFiles@2` | `Archive@1` |
| `PublishPipelineArtifact@1` | `PublishArtifact@1` |
| `AzureCLI@2` | Dropped; TODO comment and a failing `script` stub |
| `Agent.OS` | `Windows_NT` to `Windows` |

Three TODOs remain, so the exit code is `2`.

## After conversion

`ci-migrate` does not touch server configuration. Recreate it on the platform:

1. **Service connections.** One per git host (`ms-git-repos` for Azure Repos, `github`, `gitlab`, `generic-git`) and per registry. Replace every `TODO-connection`. See [../api/rest.md](../api/rest.md#apiconnections).
2. **Pools and agents.** Create self-hosted pools and register agents. Replace every `TODO-pool`. See [../agents.md](../agents.md).
3. **Environments and checks.** Create each environment and add its checks. Source approvals become an `approval` check; branch control, required template and exclusive lock map to `branch_control`, `required_template` and `exclusive_lock`. See [../environments-and-approvals.md](../environments-and-approvals.md).
4. **Variable groups and secure files.** Recreate them. Map each secret explicitly in `env:`. Secrets are never mapped automatically. See [../variables.md](../variables.md).
5. **TODO stubs.** Replace every `script` stub with a real script.
6. **Script files.** Change `##vso[` to `##ci[` in `.ps1` and `.sh` files.
7. **Compile.** Queue a run on a branch and fix the diagnostics.

## Open items

- **TBD:** exit codes other than `0` and `2`.
- **TBD:** the exact text of TODO comments and stubs (shown above as illustrative), and whether the stub fails (proposed: `exit 1`).
- **TBD:** how `--templates-dir` writes its output (in place or to another folder).
- **TBD:** whether original YAML comments are kept.
- **TBD:** the report format on stdout.
- **TBD:** whether the env-var forms of renamed variables (`SYSTEM_TEAMPROJECT` and so on) inside scripts are rewritten.
- **TBD:** handling of repository types other than `git` and `github` (for example Bitbucket), and the value the tool writes for `Build.Repository.Provider` comparisons when it cannot know the connection.
- **TBD:** the full per-task input rename list.
- **O2:** the identifier of the `ms-git-repos` connection kind.
