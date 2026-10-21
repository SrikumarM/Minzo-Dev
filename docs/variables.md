# Variables

> Status: design specification (Phase A). Not implemented yet.

This page lists every predefined variable and explains user variables, precedence, secrets,
environment-variable mapping, output variables, variable groups and queue-time variables. The
syntax to read variables is in [expressions.md](expressions.md).

## Contents

- [Reading variables](#reading-variables)
- [Predefined variables](#predefined-variables)
  - [Agent](#agent)
  - [Build](#build)
  - [Pipeline](#pipeline)
  - [System](#system)
  - [Environment](#environment)
  - [Strategy](#strategy)
  - [Resources](#resources)
- [User variables and precedence](#user-variables-and-precedence)
- [Secret variables](#secret-variables)
- [Environment-variable mapping](#environment-variable-mapping)
- [Output variables](#output-variables)
- [Variable groups](#variable-groups)
- [Queue-time and pipeline-settings variables](#queue-time-and-pipeline-settings-variables)

## Reading variables

| Where | Syntax | Example |
|---|---|---|
| Step inputs, script text, `env` values | `$(name)` macro | `$(Build.SourcesDirectory)` |
| Runtime expressions and conditions | `variables['name']` or `variables.name` | `eq(variables['Build.Reason'], 'Manual')` |
| Compile-time expressions | `${{ variables['name'] }}` | only for variables marked "yes" below |
| Process environment | mapped name | `$BUILD_SOURCESDIRECTORY`, `$env:BUILD_SOURCESDIRECTORY` |

```yaml
steps:
  - bash: |
      echo "macro:   $(Build.SourceBranchName)"
      echo "env var: $BUILD_SOURCEBRANCHNAME"
  - pwsh: Write-Host "env var $env:BUILD_SOURCEBRANCHNAME"
    condition: eq(variables['Agent.OS'], 'Windows')
```

## Predefined variables

The **Compile time** column says whether the variable is part of the template-safe set that
`${{ }}` can read (see [expressions.md](expressions.md#compile-time-context)). Example paths use
an agent configured with `--work D:\ci\_work` and a pipeline with id `7`.

### Agent

Available in jobs that run on an agent. Not available in `pool: server` jobs.

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Agent.Id` | `42` | no | Numeric id the server assigned at registration. |
| `Agent.Name` | `web-01` | no | Agent name (`ci-agent configure --name`). Default when `--name` is absent: TBD. |
| `Agent.MachineName` | `WEB-01` | no | Host name of the machine. |
| `Agent.OS` | `Windows` | no | `Linux`, `Windows` or `Darwin`. |
| `Agent.OSArchitecture` | `X64` | no | CPU architecture. Value set TBD. |
| `Agent.Version` | `1.0.0` | no | Agent version. |
| `Agent.HomeDirectory` | `C:\ci-agent` | no | Folder that holds the agent binary. |
| `Agent.WorkFolder` | `D:\ci\_work` | no | Root work folder (`--work`). |
| `Agent.BuildDirectory` | `D:\ci\_work\7` | no | Workspace of this pipeline on this agent: `_work/<pipelineId>/`. |
| `Agent.TempDirectory` | TBD | no | Temporary folder for the job. `SecureFileDownload@1` writes here; the files are deleted at job end. Path TBD. |
| `Agent.ToolsDirectory` | TBD | no | Folder where tool-installer tasks put tools. Path TBD. |
| `Agent.JobName` | `Compile` | no | Name of the running job. |
| `Agent.JobStatus` | `Succeeded` | no | Status of the job so far: `Succeeded`, `SucceededWithIssues`, `Failed` or `Canceled`. Step status functions use it. |

### Build

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Build.BuildId` | `1234` | no | Run id. Unique across the server. |
| `Build.BuildNumber` | `20261020.3` | no | Run number from root `name`. A step can change it with `build.updatebuildnumber`. |
| `Build.DefinitionName` | `orders-api` | yes | Pipeline name. |
| `Build.Reason` | `IndividualCI` | yes | Why the run started. See [Build.Reason values](#buildreason-values). |
| `Build.RequestedFor` | `Jane Doe` | yes | Person the run is for: the pusher, or the user who queued it. |
| `Build.RequestedForEmail` | `jane.doe@example.com` | no | That person's email. |
| `Build.SourceBranch` | `refs/heads/main` | yes | Full ref the run builds. |
| `Build.SourceBranchName` | `main` | yes | Last segment of `Build.SourceBranch` (`refs/heads/release/2.1` gives `2.1`). |
| `Build.SourceVersion` | `9f1c0b7e…` (40 hex chars) | yes | Commit SHA the run builds. |
| `Build.SourceVersionMessage` | `Fix login redirect` | no | Commit message of `Build.SourceVersion`. |
| `Build.Repository.ID` | TBD | yes | Id of the pipeline's repository on its git host. Format TBD. |
| `Build.Repository.Name` | `platform/orders-api` | yes | Repository path on the git host. |
| `Build.Repository.Provider` | `github` | yes | `git`, `github` or `gitlab`. |
| `Build.Repository.Uri` | `https://git.example.internal/platform/orders-api.git` | yes | Repository URL on the git host. |
| `Build.Repository.LocalPath` | `D:\ci\_work\7\s` | TBD | Folder where `self` is checked out. Listed under `Build.Repository.*`, but the path exists only on the agent; compile-time value TBD. |
| `Build.SourcesDirectory` | `D:\ci\_work\7\s` | no | Sources folder `s/`. |
| `Build.ArtifactStagingDirectory` | `D:\ci\_work\7\a` | no | Staging folder `a/`, recreated for every run. Same as `Build.StagingDirectory`. |
| `Build.StagingDirectory` | `D:\ci\_work\7\a` | no | Same folder as `Build.ArtifactStagingDirectory`. |
| `Build.BinariesDirectory` | `D:\ci\_work\7\b` | no | Binaries folder `b/`. |
| `Build.IsRedeploy` | `False` | yes | `True` when the run is a redeploy of an older run, else `False`. Always `False` at compile time, because a redeploy reuses the stored Plan; test it in a runtime condition. |
| `Build.RedeployOfBuildId` | `1201` | no | Run id of the source run of a redeploy. Value in a normal run: TBD (expected empty). |

#### Build.Reason values

| Value | The run started because |
|---|---|
| `Manual` | A user queued it. |
| `IndividualCI` | A push matched `trigger`. |
| `BatchedCI` | Several pushes matched `trigger` with `batch: true` and were combined. |
| `Schedule` | A `schedules` entry fired. |
| `PullRequest` | A pull request matched `pr`. |
| `ResourceTrigger` | A pipeline resource's run completed (see [yaml-reference.md](yaml-reference.md#pipeline-resources)). |
| `Redeploy` | A user redeployed an older successful run (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md)). |

```yaml
- stage: Build
  # the server's redeploy guard removes this stage anyway; the condition documents intent
  condition: and(succeeded(), ne(variables['Build.IsRedeploy'], 'True'))
```

### Pipeline

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Pipeline.Workspace` | `D:\ci\_work\7` | no | Root of the job workspace. Artifacts download to `$(Pipeline.Workspace)/<artifact>`. Checkout `path` is relative to it. |

### System

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `System.ServerUri` | `https://ci.example.internal/` | yes | Public URL of the server. |
| `System.Project` | `retail` | yes | Project name. |
| `System.ProjectId` | `3` | yes | Project id. |
| `System.DefinitionId` | `7` | yes | Pipeline id. |
| `System.JobId` | TBD | TBD¹ | Id of the running job. |
| `System.JobName` | `Compile` | TBD¹ | Name of the running job. |
| `System.JobDisplayName` | `Compile the app` | TBD¹ | `displayName` of the running job. |
| `System.JobAttempt` | `1` | TBD¹ | Attempt number of the job, starting at 1. |
| `System.JobPositionInPhase` | `2` | TBD¹ | Position of this copy among matrix legs or parallel slots, starting at 1. |
| `System.TotalJobsInPhase` | `4` | TBD¹ | Number of matrix legs or parallel slots of the job. |
| `System.StageName` | `Build` | TBD¹ | Name of the running stage. |
| `System.StageAttempt` | `1` | TBD¹ | Attempt number of the stage, starting at 1. |
| `System.PhaseName` | `Compile` | TBD¹ | Name of the job as declared in YAML, shared by its matrix legs and parallel slots. TBD: confirm. |
| `System.PlanId` | TBD | TBD¹ | Id of the run's plan. |
| `System.HostType` | `build` | No | Kind of run that hosts the step. Always `build` on this platform. |
| `System.TaskInstanceId` | `6f1c…` | No | Id of the current step instance in the run timeline. Used by callback-style tasks. |
| `System.TimelineId` | `9d2e…` | No | Id of the run's timeline. Used by callback-style tasks. |
| `System.ArtifactsDirectory` | `D:\ci\_work\7\a` | No | Default download folder of the build-artifact download tasks. Same folder as `Build.ArtifactStagingDirectory`. |
| `System.DefaultWorkingDirectory` | `D:\ci\_work\7\s` | TBD¹ | Default working folder of steps. TBD: effect of `checkout.workspaceRepo`. |
| `System.AccessToken` | `***` | no | Short-lived token scoped to the job. Secret: map it through `env` to use it. Secrets are never written into the plan, so it is never available at compile time. Allowed API calls TBD. |
| `System.Debug` | `false` | yes | `true` turns on debug output, including `##[debug]` lines. Exact effect TBD. |
| `System.PullRequest.PullRequestId` | `57` | yes | Pull request number. Pull-request runs only. |
| `System.PullRequest.SourceBranch` | `refs/heads/feature/login` | yes | Pull request source branch. |
| `System.PullRequest.SourceCommitId` | `3c8d51fa…` (40 hex chars) | yes | Head commit of the pull request. Pull-request runs only. The run's status is reported on this commit ([git-hosts.md](git-hosts.md#51-what-is-reported)). |
| `System.PullRequest.TargetBranch` | `refs/heads/main` | yes | Pull request target branch. |
| `System.PullRequest.IsFork` | `False` | yes | `True` when the source branch is in a fork. |

¹ The template-safe set includes `System.*`, but these values belong to a job, stage or attempt
that does not exist yet while the pipeline compiles. What they return at compile time is TBD.

### Environment

Set in deployment jobs only (see [yaml-reference.md](yaml-reference.md#deployment-jobs)).

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Environment.Name` | `production` | no | Environment name. |
| `Environment.Id` | `5` | no | Environment id. |
| `Environment.ResourceName` | `web-01` | no | Target resource of this dispatch. `virtualMachine` targets only. |
| `Environment.ResourceId` | `12` | no | Id of the target resource. `virtualMachine` targets only. |

### Strategy

Set in deployment jobs (see [deployment-strategies.md](deployment-strategies.md)). Values in
matrix and parallel jobs: TBD.

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Strategy.Name` | `rolling` | no | `runOnce` or `rolling`. |
| `Strategy.CycleName` | `Iteration` | no | `PreIteration`, `Iteration` or `PostIteration`. Mapping of cycles to hooks and batches: TBD. |

### Resources

Set for every declared resource. Read them as `$(resources.pipeline.api.runID)` or
`variables['resources.repositories.templates.version']`.

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `resources.repositories.<alias>.name` | `platform/pipeline-templates` | no | Repository path. |
| `resources.repositories.<alias>.ref` | `refs/tags/v3.2.0` | no | Ref from the YAML. |
| `resources.repositories.<alias>.type` | `git` | no | Repository type. |
| `resources.repositories.<alias>.id` | TBD | no | Repository id on the git host. |
| `resources.repositories.<alias>.url` | `https://git.example.internal/platform/pipeline-templates.git` | no | Repository URL on the git host. |
| `resources.repositories.<alias>.version` | `a41d93c2…` | no | Commit SHA the server pinned for this run. |
| `resources.pipeline.<alias>.runID` | `1180` | no | Run id of the consumed run. |
| `resources.pipeline.<alias>.runName` | `20261019.2` | no | Run number of the consumed run. |
| `resources.pipeline.<alias>.pipelineName` | `orders-api` | no | Source pipeline name. |
| `resources.pipeline.<alias>.sourceBranch` | `refs/heads/main` | no | Branch of the consumed run. |
| `resources.pipeline.<alias>.sourceCommit` | `9f1c0b7e…` | no | Commit of the consumed run. |
| further `resources.pipeline.<alias>.*` | — | no | Full list TBD. |

## User variables and precedence

User variables come from YAML (`variables` at root, stage and job), matrix legs, variable
groups, queue-time values, pipeline settings and `task.setvariable` at runtime.

Precedence, highest first:

1. job `variables`
2. stage `variables`
3. root `variables`
4. queue-time variables
5. pipeline-settings variables

```yaml
variables:
  logLevel: info                 # root

stages:
  - stage: Test
    variables:
      logLevel: debug            # stage beats root
    jobs:
      - job: A
        steps:
          - script: echo $(logLevel)        # debug
      - job: B
        variables:
          logLevel: trace        # job beats stage
        steps:
          - script: echo $(logLevel)        # trace
```

Runtime changes:

- A step can set or change a variable with `task.setvariable`. The new value is visible from the
  **next** step on, not in the step that set it.
- A variable defined with `readonly: true`, or set with `isReadOnly=true`, cannot be changed
  afterwards.

TBD: precedence of matrix-leg variables against job `variables`; order between entries of one
list-form block (for example a `group` and a later `name`/`value` with the same name); whether a
user variable may reuse a predefined name.

## Secret variables

A secret is a variable whose value is encrypted at rest and masked in logs. Secrets come from
variable groups, pipeline settings, `task.setvariable ...;isSecret=true`, `task.setsecret`, and
the job token `System.AccessToken`.

Rules:

- Secrets are **never** mapped to process environment variables automatically. Map each one
  explicitly in the step's `env`.
- `$(secretName)` macros in inputs work; the value is masked in the log.
- Every log line is masked as `***` on the agent and again on the server. Base64 and
  URL-encoded forms of the value are masked too.
- A value marked secret at runtime is masked from the next log line on.
- Secrets are never written into the plan, the timeline or the audit log, and are not available
  to `${{ }}`.
- A job receives only the secrets it references.
- A variable name that starts with `secret` (any case) is rejected. TBD: whether this also
  applies to runtime `task.setvariable`.

```yaml
variables:
  - group: docker-api-secrets          # holds REGISTRY_TOKEN, marked secret

steps:
  - bash: echo "$REGISTRY_TOKEN" | docker login registry.internal -u ci --password-stdin
    env:
      REGISTRY_TOKEN: $(REGISTRY_TOKEN)   # explicit mapping is required
```

Without the `env` entry, `$REGISTRY_TOKEN` is empty in the script.

## Environment-variable mapping

Every non-secret variable becomes a process environment variable for each step:

1. Upper-case the name.
2. Replace each `.` with `_`.

| Variable | Environment variable |
|---|---|
| `Build.SourcesDirectory` | `BUILD_SOURCESDIRECTORY` |
| `System.PullRequest.TargetBranch` | `SYSTEM_PULLREQUEST_TARGETBRANCH` |
| `System.PullRequest.SourceCommitId` | `SYSTEM_PULLREQUEST_SOURCECOMMITID` |
| `dotnetConfiguration` | `DOTNETCONFIGURATION` |
| `resources.pipeline.api.runID` | `RESOURCES_PIPELINE_API_RUNID` |

The agent builds each step's environment in this order: mapped non-secret variables, then the
step's `env` mapping, then `PATH` prepends from `task.prependpath`. A step `env` key with the
same name as a mapped variable therefore wins.

```yaml
variables:
  dotnetConfiguration: Release

steps:
  - bash: echo "$DOTNETCONFIGURATION"           # Release
  - pwsh: Write-Host $env:DOTNETCONFIGURATION    # Release
  - bash: echo "$DOTNETCONFIGURATION"           # Debug
    env:
      DOTNETCONFIGURATION: Debug
```

TBD: how other characters (space, `-`) in a name are mapped.

## Output variables

An output variable is set by a named step and read by later steps, later jobs or later stages.

Set it with `isOutput=true` in a step that has a `name`:

```yaml
- bash: echo "##ci[task.setvariable variable=packageName;isOutput=true]MyApp.zip"
  name: meta
```

Tasks declare outputs in their manifest (for example `IISSiteDeploy@1` sets `backupFile`, and
`ArtifactDownload@1` sets `runId`). They are read the same way.

| Reader | Syntax |
|---|---|
| A later step, same job | `$(meta.packageName)` |
| A job in the same stage | `$[ dependencies.<job>.outputs['meta.packageName'] ]` |
| A job in a later stage | `$[ stageDependencies.<stage>.<job>.outputs['meta.packageName'] ]` |
| From a deployment job | key forms `<job>.<step>.<var>` and `<hook>_<resource>.<step>.<var>` (see [expressions.md](expressions.md#deployment-job-output-keys)) |

Same job, task output:

```yaml
steps:
  - task: IISSiteDeploy@1
    name: iis
    inputs:
      WebSiteName: MyApp
      Package: $(Pipeline.Workspace)/drop/MyApp.zip
      backupPath: D:\ci-backups\MyApp      # extension; without it no backup is taken
  - powershell: Write-Host "Backup at $(iis.backupFile)"
```

Later job:

```yaml
jobs:
  - job: Version
    steps:
      - bash: echo "##ci[task.setvariable variable=semver;isOutput=true]1.4.$(Build.BuildId)"
        name: calc
  - job: Release
    dependsOn: Version
    variables:
      semver: $[ dependencies.Version.outputs['calc.semver'] ]
    steps:
      - script: echo Releasing $(semver)
```

Later stage:

```yaml
- stage: Deploy
  dependsOn: Build
  variables:
    packageName: $[ stageDependencies.Build.Compile.outputs['meta.packageName'] ]
```

A variable set **without** `isOutput=true` is visible as `$(name)` in later steps of the same
job only. TBD: whether an output variable is also readable as plain `$(name)` in its own job.

## Variable groups

A variable group is a named set of variables kept in the server's library. Values marked secret
are encrypted. Admins manage groups in the UI and API (see [rbac.md](rbac.md)).

Use a group with the list form of `variables`:

```yaml
variables:
  - group: docker-api-secrets
  - name: image
    value: registry.internal/acme/orders-api
```

- Group values load at runtime. They are not available to `${{ }}` (TBD: confirm).
- Secret values in a group follow the [secret rules](#secret-variables).
- TBD: whether a pipeline must be explicitly authorized to use a group.

## Queue-time and pipeline-settings variables

**Queue-time variables** are name/value pairs sent when a run is queued manually (the
`variables` field of the queue request; see [api/rest.md](api/rest.md)).

```http
POST /api/projects/retail/pipelines/7/runs
{ "branch": "refs/heads/main",
  "parameters": { "maxParallel": "2" },
  "variables": { "logLevel": "debug" } }
```

**Pipeline-settings variables** are stored with the pipeline on the server and edited by users
with `pipelines.manage`.

Both rank **below** every YAML scope. A queue-time value cannot override a variable that the
YAML defines; use a runtime parameter for values that users must be able to change.

TBD: whether pipeline-settings variables must be flagged before they can be set at queue time.
