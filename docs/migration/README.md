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
4. Task names and versions (`CopyFiles@2` to `FileCopy@1`), with the per-task input renames.
5. `Agent.OS` comparisons (`Windows_NT` to `Windows`).
6. Repository `type`.

It reports, as `# TODO(ci-migrate):` comments:

- tasks that cannot run in v1 (Cloud, Svc, Gated, Dep, or a later tier), each with a TODO comment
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

Every one of the 167 source tasks has a platform task. The canonical list is
[task-map.md](task-map.md), which gives the platform name, category and tier of each.
Inputs keep the source names, casing, aliases, defaults and allowed values. The exception is
an input or value that carries a vendor brand: it gets a generic replacement, listed in
[input-renames.md](input-renames.md).

What the tool does per tier:

| Tier | Conversion | After conversion |
|---|---|---|
| T1 | Rename the task to `<Platform>@1` and apply the input renames | Runs in v1 |
| T2, T3 | Same | Compile error "task not implemented yet" until that tier ships |
| Cloud | Same, plus a `# TODO(ci-migrate):` noting that it needs a cloud provider adapter (backlog) | Compile error until an adapter exists |
| Svc | Same, plus a TODO naming the platform service it needs | Compile error until that service exists |
| Gated | Same, plus a TODO warning that it logs in to another machine | Rejected unless an admin enables `allowRemoteLoginTasks` |
| Dep | Rename to the deprecated twin **and** add a TODO naming the replacement task | Compile error (not planned) |

A TODO left in the output makes the exit code `2`.

### Unsupported keys

The platform rejects these with a precise compile error. The tool reports each one as a TODO.

| Key | Why | Instead |
|---|---|---|
| `pool.vmImage` | No hosted agents | `pool: <self-hosted pool name>` |
| `strategy.canary` | Not supported | `rolling` with a small `maxParallel` |
| `environment.resourceType: Kubernetes` | Not supported | `virtualMachine` resources, or `KubectlRun@1` (T3) |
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
      name: Platform/pipeline-templates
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
      name: Platform/pipeline-templates
      ref: refs/tags/v3.2.0
      # TODO(ci-migrate): set the service connection that hosts this repository.
      endpoint: TODO-connection

steps:
  - checkout: self
  - task: DotNetCli@1                      # tier 2
    inputs:
      command: publish
      projects: src/App/App.csproj
      arguments: -c Release -o $(Build.ArtifactStagingDirectory)/site
  - task: PowerShellScript@1
    displayName: Stamp version
    inputs:
      targetType: inline
      script: |
        $v = "1.0.$(Build.BuildId)"
        Write-Host "##ci[task.setvariable variable=appVersion]$v"
        Write-Host "##ci[task.logissue type=warning]Built for $(System.Project) with 100%25 tests"
        Write-Host "Server: $(System.ServerUri)"
  - task: FileArchive@1
    inputs:
      rootFolderOrFile: $(Build.ArtifactStagingDirectory)/site
      includeRootFolder: false
      archiveType: zip
      archiveFile: $(Build.ArtifactStagingDirectory)/pkg/app.zip
  - task: ArtifactPublish@1
    inputs:
      targetPath: $(Build.ArtifactStagingDirectory)/pkg
      artifact: drop
  # TODO(ci-migrate): CloudCli@1 needs a cloud provider adapter (backlog); it will not compile yet.
  - task: CloudCli@1
    inputs:
      cloudConnection: prod-subscription     # renamed input, see input-renames.md
      scriptType: pscore
      scriptLocation: inlineScript
      inlineScript: az webapp restart --name app --resource-group rg
  - script: echo Windows build
    condition: eq(variables['Agent.OS'], 'Windows')
```

What changed:

| Line | Change |
|---|---|
| `pool.vmImage` | Reported; placeholder pool |
| `resources.repositories[templates]` | `endpoint` placeholder added |
| `DotNetCoreCLI@2` | `DotNetCli@1` (tier 2) |
| `PowerShell@2` | `PowerShellScript@1`; `##vso[` to `##ci[`; `%AZP25` to `%25`; `System.TeamProject` to `System.Project`; `System.CollectionUri` to `System.ServerUri` |
| `ArchiveFiles@2` | `FileArchive@1` |
| `PublishPipelineArtifact@1` | `ArtifactPublish@1` |
| `AzureCLI@2` | `CloudCli@1`; `azureSubscription` to `cloudConnection`; TODO: Cloud tier (backlog) |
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
