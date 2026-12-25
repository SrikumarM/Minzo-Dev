# Migrating from Azure Pipelines YAML

> Status: implemented after v1 (2026-10-29). It was deferred from v1 on 2026-10-21.

`minzo-migrate` is a one-time converter. It turns Azure Pipelines YAML files into the platform's `pipeline.yml` format and reports everything it cannot convert. This is the only document that names the source format. It does so only to say what the tool reads.

Azure, Azure DevOps and Azure Pipelines are trademarks of Microsoft. The platform is not affiliated with or endorsed by Microsoft. See [../TRADEMARKS.md](../TRADEMARKS.md).

Related: [../yaml-reference.md](../yaml-reference.md), [../variables.md](../variables.md), [../logging-commands.md](../logging-commands.md), [../tasks/README.md](../tasks/README.md), [../environments-and-approvals.md](../environments-and-approvals.md).

## Contents

- [What minzo-migrate is](#what-minzo-migrate-is)
- [Usage](#usage)
  - [Output and report](#output-and-report)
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

## What minzo-migrate is

- A separate Go module in `tools/migrate/`, built as the `minzo-migrate` binary.
- The core engine knows only the platform's own names. All knowledge of the source format lives in this tool, so the engine never needs it.
- It runs offline on files. It does not call any server and does not read server-side configuration.
- It is tested with golden input and output pairs.
- Its task map and input renames are generated from [task-map.md](task-map.md) and
  [input-renames.md](input-renames.md): `go generate` in `tools/migrate/` rewrites
  `tasks_gen.go`, and fails on a table row it cannot read.

Build it from the repository root (Go 1.27):

```bash
cd tools/migrate && go build -o minzo-migrate .
```

## Usage

```bash
minzo-migrate convert -i azure-pipelines.yml -o pipeline.yml [--templates-dir ./templates]
```

| Flag | Meaning |
|---|---|
| `-i` | Input pipeline file |
| `-o` | Output file. Use `pipeline.yml`, the platform's default pipeline file name. It may be the input file, to convert in place |
| `--templates-dir` | Folder of template files to convert as well, for example a checkout of the central template repository. Every `*.yml` and `*.yaml` file under it is converted in place, except under `.git/`, symlinks, and the `-i` and `-o` files. A file with nothing to convert, including an empty file or one of only comments, is not rewritten |

Convert an app repository and its template repository:

```bash
cd app-repo
minzo-migrate convert -i azure-pipelines.yml -o pipeline.yml
echo "exit: $?"

cd ../templates-repo
minzo-migrate convert -i pipelines/dotnet-iis.yml -o pipelines/dotnet-iis.yml --templates-dir .
```

Commit the output on a branch and review every `# TODO(minzo-migrate):` line before you merge.

### Output and report

Each TODO is a head comment on the line it concerns. When the tool replaced a value, a second
line gives the original:

```yaml
# TODO(minzo-migrate): pool.vmImage is not supported (no hosted agents). Name a self-hosted pool.
#   Original: vmImage: windows-latest
pool:
  name: TODO-pool
```

On stdout the tool prints one line per TODO left in the files it read, with the line number in
the output file, then a summary that counts the files it wrote. Errors go to stderr.

```text
pipeline.yml:5: TODO(minzo-migrate): pool.vmImage is not supported (no hosted agents). Name a self-hosted pool.
converted 1 file(s), 1 TODO(s)
```

The TODO count includes TODO comments left from an earlier run, and platform task names are left
alone, so converting a file twice changes nothing and still exits `2` until every TODO is gone.

## What it converts

1. The output file name is whatever `-o` says (`pipeline.yml` is the platform's default). No
   other file is renamed.
2. Logging commands (`##vso[` to `##mz[`) and the `%AZP25` escape (to `%25`) in every string
   value, which covers inline scripts.
3. Predefined variable names, from the [variables table](#variables), including their
   environment-variable forms in scripts.
4. Task names and versions (`CopyFiles@2` to `FileCopy@1`), with the per-task input renames.
5. `Agent.OS` comparisons (`Windows_NT` to `Windows`).
6. Repository `type`, and `Build.Repository.Provider` comparisons.

Original YAML comments and key order are kept.

It reports, as `# TODO(minzo-migrate):` comments:

- Cloud, Svc and Dep tasks, which do not compile yet (except `CloudCli@1`, [Tasks](#tasks)), Gated
  tasks, and tasks that are not in the task map
- `vmImage` and other unsupported keys
- repository types and providers with no platform equivalent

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
| `##vso[task.setvariable variable=x;isSecret=…;isOutput=…;isReadOnly=…]value` | `##mz[task.setvariable variable=x;isSecret=…;isOutput=…;isReadOnly=…]value` |
| `##vso[task.setsecret]value` | `##mz[task.setsecret]value` |
| `##vso[task.logissue type=error;…]msg` | `##mz[task.logissue type=error;…]msg` |
| `##vso[task.complete result=…]msg` | `##mz[task.complete result=…]msg` |
| `##vso[task.prependpath]path` | `##mz[task.prependpath]path` |
| `##vso[task.setprogress value=…]` | `##mz[task.setprogress value=…]` |
| `##vso[task.uploadfile]`, `task.addattachment`, `task.uploadsummary` | Same action under `##mz[`. Not supported yet: the agent ignores it with a warning |
| `##vso[artifact.upload artifactname=…]` | `##mz[artifact.upload artifactname=…]`. Not supported yet: the agent ignores it with a warning. Use `ArtifactPublish@1` |
| `##vso[build.updatebuildnumber]`, `build.addbuildtag`, `build.uploadlog` | Same action under `##mz[`. Not supported yet: the agent ignores it with a warning |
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

The tool rewrites the names in macros (`$(System.TeamProject)`), in expressions (`variables['System.TeamProject']`) and in inline scripts. Names match without case. Other predefined variables keep their names, for example `Build.BuildId`, `Build.SourceBranch`, `Agent.TempDirectory`. The full list is in [../variables.md](../variables.md).

Inside scripts it also rewrites the environment-variable forms, as whole words, in `$env:X`,
`$X`, `${X}` and `%X%`:

| Source | Platform |
|---|---|
| `SYSTEM_TEAMFOUNDATIONCOLLECTIONURI`, `SYSTEM_COLLECTIONURI` | `SYSTEM_SERVERURI` |
| `SYSTEM_TEAMPROJECT` | `SYSTEM_PROJECT` |
| `SYSTEM_TEAMPROJECTID` | `SYSTEM_PROJECTID` |

### Agent.OS values

| Source value | Platform value |
|---|---|
| `Windows_NT` | `Windows` |
| `Linux` | `Linux` |
| `Darwin` | `Darwin` |

Rewritten in conditions (`eq(variables['Agent.OS'], 'Windows_NT')`) and in demands (`Agent.OS -equals Windows_NT`). A `condition` value, or a `${{ }}` template expression used as a key, counts as a condition when it names `Agent.OS`. Script text is not touched, because there `Windows_NT` is usually the value of the operating system's own `OS` variable.

### Repository type and provider

| Source | Platform |
|---|---|
| `resources.repositories[].type: git` (Azure Repos) | `type: git` + `endpoint: <connection>`. The connection's kind (`ms-git-repos`) decides the provider. With no `endpoint`, the tool writes `endpoint: TODO-connection` and a TODO |
| `resources.repositories[].type: github` | `type: github`, `endpoint` kept |
| `resources.repositories[].type: githubenterprise` | `type: github` + a TODO to point `endpoint` at a `github` connection for the enterprise server |
| `resources.repositories[].type: bitbucket`, or any other type | Kept, with a TODO: "repository type `<x>` has no connection kind; use generic-git" |
| `Build.Repository.Provider` = `TfsGit` | `git`. A pipeline whose connection is of kind `ms-git-repos` compares against `ms-git-repos` instead ([../variables.md](../variables.md)); the tool cannot know the connection |
| `Build.Repository.Provider` = `GitHub`, `GitHubEnterprise` | `github` |
| `Build.Repository.Provider` = `Bitbucket` | Kept, with a TODO |
| `pool.vmImage` | Not supported: there are no hosted agents. Reported as a TODO |

Provider values are rewritten in conditions only, the same way as `Agent.OS`.

### Tasks

Every one of the 167 source tasks has a platform task. The canonical list is
[task-map.md](task-map.md), which gives the platform name, category and tier of each.
Inputs keep the source names, casing, aliases, defaults and allowed values. The exception is
an input or value that carries a vendor brand: it gets a generic replacement, listed in
[input-renames.md](input-renames.md).

What the tool does per tier:

| Tier | Conversion | After conversion |
|---|---|---|
| T1 | Rename the task to `<Platform>@1` and apply the input renames | Runs |
| T2, T3 | Same | Runs: every T2 and T3 task has shipped |
| Cloud | Same, plus a `# TODO(minzo-migrate):` noting that it needs a cloud provider adapter (backlog) | Compile error: not built yet. Exception: `CloudCli@1` is built and runs with a `cloud` connection (AWS, Azure or OCI), although the tool still adds the TODO |
| Svc | Same, plus a TODO naming the platform service it needs (the Note column of [task-map.md](task-map.md)) | Compile error until that service exists |
| Gated | Same, plus a TODO warning that it logs in to another machine | Compile error: these tasks were removed. Run the steps in a deployment job on an agent installed on that machine |
| Dep | Rename to the deprecated twin **and** add a TODO naming the replacement task when the Note column of [task-map.md](task-map.md) names one ("use ..."), else saying it is not planned | Compile error (not planned) |

A TODO left in the output makes the exit code `2`.

An older source task that does the same work as a newer one (for example `NodeTool@0` and
`UseNode@1`) maps to the newer one's platform task and is converted like any other row of that
tier. When the Note column of [task-map.md](task-map.md) starts with `check`, the tool adds a TODO
with that text, because a rename cannot carry the difference over.

- The source task name matches without case, and its version is ignored: every major version
  of a source task becomes the same `@1` platform task.
- A task that is not in the task map, such as a marketplace extension, is kept with a TODO.
  A task that already has a platform name is left alone.
- Input and alias renames match the input name without case. A value rename applies only to the
  input its row names. Rows for a default, a type or a demand rename nothing in a pipeline file:
  a default applies only when the input is left out, and then the platform's default applies.
- When a rename would give a step two inputs of the same name, for example `azureSubscription`
  and its alias `connectedServiceNameARM`, which both become `cloudConnection`, the second keeps
  its name and gets a TODO.
- An output-variable rename (for example `JENKINS_JOB_ID` to `EXTERNAL_JOB_ID`) applies to every
  whole-word use of the old name in a file that uses that task, which covers `$(step.var)` and
  `outputs['step.var']`. The old name may follow `_`, which covers the step-prefixed
  environment-variable form (`$DEPLOY_APPSERVICEAPPLICATIONURL`). An all-capitals use becomes
  all capitals.

### Unsupported keys

The platform rejects these with a precise compile error. The tool reports each one as a TODO and
keeps the key, except `pool.vmImage`, which becomes `name: TODO-pool` (or is removed when the
pool already has a `name`). A `vmImage` key outside a `pool`, for example in a parameter's
default, gets a TODO and is not rewritten. It cannot tell from the file which agents a container job runs on,
so it does not report Windows container jobs.

| Key | Why | Instead |
|---|---|---|
| `pool.vmImage` | No hosted agents | `pool: <self-hosted pool name>` |
| `strategy.canary` | Not supported | `rolling` with a small `maxParallel` |
| `environment.resourceType: Kubernetes` | Not supported | `virtualMachine` or `pool` resources, or `KubectlRun@1` (T3) |
| `resources.builds`, `resources.packages`, `resources.webhooks` | Not supported | `resources.pipelines`, or a script |
| `checkout.lfs` | Not supported | A `script` step that runs git-lfs |
| Container jobs on Windows agents | Later milestone | A Linux agent with Docker |

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Converted cleanly. No TODO left |
| `2` | Converted, but manual work remains: at least one `# TODO(minzo-migrate):` |
| `1` | Usage error, or a file that could not be read, parsed as YAML or written. Nothing is replaced then: every file is converted and written to a temporary file beside it before any is renamed over its target, which also keeps a file converted in place whole if the tool stops halfway. The target's file mode is kept |

Use the exit code in a batch script to list repositories that need attention:

```bash
for repo in */; do
  ( cd "$repo" && minzo-migrate convert -i azure-pipelines.yml -o pipeline.yml ) || echo "manual work: $repo"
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
- **Tiers.** Tasks that map to Cloud, Svc, Gated or Dep names do not compile, except `CloudCli@1`; the Gated tasks,
  which logged in to another machine, were removed. Every T1, T2 and T3 task runs.
- **Source versions.** Inputs are cloned from the latest source version. An input that only an
  older version had fails at compile time.
- **Formatting.** The output is written by a YAML encoder. Comments, key order and block-scalar
  scripts are kept. The encoder drops every blank line; the tool then puts one blank line before
  each top-level key after the first, above its comments, so blank lines inside nested blocks are
  lost. Flow collections lose their inner spaces (`[ main ]` becomes `[main]`), indentation
  becomes two spaces, line endings become LF, a leading `---` is dropped, and a comment after the
  last item of a block (a foot comment) can move to another indentation, up to column 0. Blanks
  at the end of lines in a block scalar (`|` or `>`) are removed, because they would make the
  encoder write the whole script as a quoted string.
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
$ minzo-migrate convert -i azure-pipelines.yml -o pipeline.yml
pipeline.yml:5: TODO(minzo-migrate): pool.vmImage is not supported (no hosted agents). Name a self-hosted pool.
pipeline.yml:19: TODO(minzo-migrate): set the service connection that hosts this repository.
pipeline.yml:48: TODO(minzo-migrate): CloudCli@1 needs a cloud provider adapter (backlog); it will not compile yet.
converted 1 file(s), 3 TODO(s)
$ echo $?
2
```

After: `pipeline.yml`

```yaml
trigger:
  branches:
    include: [main]

# TODO(minzo-migrate): pool.vmImage is not supported (no hosted agents). Name a self-hosted pool.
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
      # TODO(minzo-migrate): set the service connection that hosts this repository.
      endpoint: TODO-connection

steps:
  - checkout: self
  - task: DotNetCli@1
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
        Write-Host "##mz[task.setvariable variable=appVersion]$v"
        Write-Host "##mz[task.logissue type=warning]Built for $(System.Project) with 100%25 tests"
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
  # TODO(minzo-migrate): CloudCli@1 needs a cloud provider adapter (backlog); it will not compile yet.
  - task: CloudCli@1
    inputs:
      cloudConnection: prod-subscription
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
| `PowerShell@2` | `PowerShellScript@1`; `##vso[` to `##mz[`; `%AZP25` to `%25`; `System.TeamProject` to `System.Project`; `System.CollectionUri` to `System.ServerUri` |
| `ArchiveFiles@2` | `FileArchive@1` |
| `PublishPipelineArtifact@1` | `ArtifactPublish@1` |
| `AzureCLI@2` | `CloudCli@1`; `azureSubscription` to `cloudConnection`; TODO: Cloud tier (backlog) |
| `Agent.OS` | `Windows_NT` to `Windows` |

Three TODOs remain, so the exit code is `2`. The third one is out of date: `CloudCli@1` is built.
Create a `cloud` connection with that name, then delete the comment. `CloudCli@1` has no
`connectionType` and no `ciServerConnection` input, so remove them where the source step set them.

## After conversion

`minzo-migrate` does not touch server configuration. Recreate it on the platform:

1. **Service connections.** One per git host (`ms-git-repos` for Azure Repos, `github`, `gitlab`, `generic-git`) and per registry, and one `cloud` connection per cloud account that `CloudCli@1` steps use. Replace every `TODO-connection`. See [../api/rest.md](../api/rest.md#apiconnections).
2. **Pools and agents.** Create self-hosted pools and register agents. Replace every `TODO-pool`. See [../agents.md](../agents.md).
3. **Environments and checks.** Create each environment and add its checks. Source approvals become an `approval` check; branch control, required template and exclusive lock map to `branch_control`, `required_template` and `exclusive_lock`. See [../environments-and-approvals.md](../environments-and-approvals.md).
4. **Variable groups and secure files.** Recreate them. Map each secret explicitly in `env:`. Secrets are never mapped automatically. See [../variables.md](../variables.md).
5. **Script files.** Change `##vso[` to `##mz[` in `.ps1` and `.sh` files.
6. **Compile.** Queue a run on a branch and fix the diagnostics.

## Open items

- **Decided (2026-10-29):** exit code `1` for a usage error or a file that cannot be read or
  parsed; nothing is written then ([Exit codes](#exit-codes)).
- **Decided (2026-10-29):** a TODO is a head comment `# TODO(minzo-migrate): <reason>`, plus
  `#   Original: <key>: <value>` when a value was replaced. No script stubs are generated: every
  source task has a platform task.
- **Decided (2026-10-29):** `--templates-dir` converts every `*.yml` and `*.yaml` under the
  folder in place, skipping `.git/`; `-i` and `-o` may be the same file.
- **Decided (2026-10-29):** original YAML comments and key order are kept.
- **Decided (2026-10-29):** stdout has one line per TODO, `<file>:<line>: TODO(minzo-migrate): <reason>`,
  then `converted <n> file(s), <m> TODO(s)` ([Output and report](#output-and-report)).
- **Decided (2026-10-29):** the environment-variable forms of renamed variables are rewritten in
  scripts ([Variables](#variables)).
- **Decided (2026-10-29):** repository types and `Build.Repository.Provider` values as in
  [the table](#repository-type-and-provider): `TfsGit` becomes `git`, other types and Bitbucket
  are kept with a TODO.
- **Decided (2026-10-29):** the per-task rename list is [input-renames.md](input-renames.md),
  read by the tool's generator.
- **O2:** the identifier of the `ms-git-repos` connection kind.
