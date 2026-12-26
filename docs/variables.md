# Variables

> Status: implemented in v1 (M7 to M14b). Variables marked "Not set yet" are not set by v1.

This page lists every predefined variable and explains user variables, precedence, secrets,
environment-variable mapping, output variables, variable groups and queue-time variables. The
syntax to read variables is in [expressions.md](expressions.md).

## Contents

- [Reading variables](#reading-variables)
- [Predefined variables](#predefined-variables)
  - [Agent](#agent)
  - [Build](#build)
  - [Pipeline](#pipeline)
  - [Common](#common)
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

When a job starts, the server gives it the predefined values its run compiled with, plus
`Build.BuildId`, `Build.BuildNumber`, `System.PlanId`, `System.JobId`, `System.JobName`,
`System.JobAttempt`, `System.StageName` and `System.StageAttempt`. Matrix legs and parallel slots
also get `System.JobPositionInPhase` and `System.TotalJobsInPhase`, and deployments get
`Environment.Name`, `Strategy.Name` and, per VM or pool target, `Environment.ResourceName` and
`Environment.ResourceId` (since M7). Since M8 the agent adds the `Agent.*` values, the folder
variables and `Strategy.CycleName`.

### Agent

Available in jobs that run on an agent. Not available in `pool: server` jobs.

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Agent.Id` | `42` | no | Numeric id the server assigned at registration. |
| `Agent.Name` | `web-01` | no | Agent name (`minzo-client configure --name`). Default when `--name` is absent: the host name. |
| `Agent.MachineName` | `WEB-01` | no | Host name of the machine. |
| `Agent.OS` | `Windows` | no | `Linux`, `Windows` or `Darwin` (macOS). |
| `Agent.OSArchitecture` | `X64` | no | CPU architecture: `X64` or `ARM64`, as the agent's capability of the same name. |
| `Agent.Version` | `1.0.0` | no | Agent version. |
| `Agent.HomeDirectory` | `C:\Program Files\Minzo` | no | Folder that holds the agent binary. |
| `Agent.WorkFolder` | `D:\ci\_work` | no | Root work folder (`--work`). |
| `Agent.BuildDirectory` | `D:\ci\_work\7` | no | Workspace of this pipeline on this agent: `_work/<pipelineId>/`. |
| `Agent.TempDirectory` | `D:\ci\_work\_temp` | no | Temporary folder for the job: `_work/_temp`. Emptied when each job starts and ends. Script tasks write their inline scripts here; `SecureFileDownload@1` writes here. |
| `Agent.ToolsDirectory` | `D:\ci\_work\_tool` | no | Folder where tool-installer tasks put tools: `_work/_tool`. Kept between jobs. |
| `Agent.JobName` | `Compile` | no | Name of the running job. |
| `Agent.JobStatus` | `Succeeded` | no | Status of the job so far: `Succeeded`, `SucceededWithIssues`, `Failed` or `Canceled`. Step status functions use it. |

### Build

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Build.BuildId` | `1234` | no | Run id. Unique across the server. In a redeploy run (made before redeploy was removed on 2026-12-09), the redeploy run's own id; the source run's id is `Build.RedeployOfBuildId`. A rerun keeps the run's id. |
| `Build.BuildNumber` | `20261020.3` | no | Run number from root `name`. A step cannot change it yet: the agent ignores `build.updatebuildnumber` with a warning. A redeploy run, made before 2026-12-09, got its own build number; to name the build it deployed, use `Build.RedeployOfBuildId` or read it from the artifact. A rerun keeps the run's build number. |
| `Build.DefinitionName` | `orders-api` | yes | Pipeline name. |
| `Build.Reason` | `IndividualCI` | yes | Why the run started. See [Build.Reason values](#buildreason-values). |
| `Build.RequestedFor` | `Jane Doe` | yes | Person the run is for. For a manual run, the user who queued it, and for a redeploy run, the user who redeployed it: their display name, else their username. For every other run, the author name of the built commit. |
| `Build.RequestedForEmail` | `jane.doe@example.com` | no | That person's email. Not set yet. |
| `Build.SourceBranch` | `refs/heads/main` | yes | Full ref the run builds: `refs/heads/<branch>`, or `refs/tags/<tag>` for a tag push. A pull request run builds `refs/pull/<number>/head` on every host, so `eq(variables['Build.SourceBranch'], 'refs/heads/main')` is never true in one; read the source branch from `System.PullRequest.SourceBranch`. |
| `Build.SourceBranchName` | `main` | yes | Last segment of `Build.SourceBranch` (`refs/heads/release/2.1` gives `2.1`; a pull request run gives `head`). |
| `Build.SourceVersion` | `9f1c0b7e…` (40 hex chars) | yes | Commit SHA the run builds. A tag is peeled to its commit. |
| `Build.SourceVersionMessage` | `Fix login redirect` | no | Commit message of `Build.SourceVersion`. Not set yet. |
| `Build.Repository.ID` | TBD | yes | Id of the pipeline's repository on its git host. Format TBD. Not set yet. |
| `Build.Repository.Name` | `platform/orders-api` | yes | Repository path under the connection URL, as registered on the pipeline. |
| `Build.Repository.Provider` | `github` | yes | The pipeline connection's kind: `github`, `gitlab` or `ms-git-repos`, and `git` for a `generic-git` connection. |
| `Build.Repository.Uri` | `https://git.example.internal/platform/orders-api.git` | yes | Clone URL the server fetches the repository from. It carries no credential. |
| `Build.Repository.LocalPath` | `D:\ci\_work\7\s` | no | The sources folder `s/`, as the agent sets it. A job with several checkouts has `self` in `s/self`. Listed under `Build.Repository.*`, but the path exists only on the agent, so `${{ }}` reads it as empty. |
| `Build.SourcesDirectory` | `D:\ci\_work\7\s` | no | Sources folder `s/`. |
| `Build.ArtifactStagingDirectory` | `D:\ci\_work\7\a` | no | Staging folder `a/`, recreated for every job. Same as `Build.StagingDirectory`. |
| `Build.StagingDirectory` | `D:\ci\_work\7\a` | no | Same folder as `Build.ArtifactStagingDirectory`. |
| `Build.BinariesDirectory` | `D:\ci\_work\7\b` | no | Binaries folder `b/`. |
| `Build.IsRedeploy` | `False` | yes | `True` only in a redeploy run made before redeploy was removed on 2026-12-09 (redeploy came in M9); every new run gets `False`. Always `False` at compile time, because a redeploy reused the stored Plan. |
| `Build.RedeployOfBuildId` | `1201` | yes (always empty) | Run id of the source run of a redeploy run made before 2026-12-09. Defined in every run: empty in every new run. |

#### Build.Reason values

| Value | The run started because |
|---|---|
| `Manual` | A user queued it. |
| `IndividualCI` | A push matched `trigger`. |
| `BatchedCI` | Pushes matched `trigger` with `batch: true` while a CI run of the branch was unfinished; when it finished, one run of the branch's newest commit started (see [yaml-reference.md](yaml-reference.md#batching)). |
| `Schedule` | A `schedules` entry fired. |
| `PullRequest` | A pull request matched `pr`. |
| `ResourceTrigger` | A push to a repository resource matched its `trigger`, or a pipeline resource's run succeeded, or finished with the stages of its trigger's `stages` filter passed (see [yaml-reference.md](yaml-reference.md#resources)). |
| `Redeploy` | A user redeployed an older successful run, from M9 until redeploy was removed on 2026-12-09. No new run gets this reason; to deploy an earlier run again, rerun its deploy stage (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md#part-2-deploying-an-earlier-build-again)). |

### Pipeline

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Pipeline.Workspace` | `D:\ci\_work\7` | no | Root of the job workspace. Artifacts download to `$(Pipeline.Workspace)/<artifact>`. Checkout `path` is relative to it. |

### Common

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Common.TestResultsDirectory` | `D:\ci\_work\7\TestResults` | no | Test results folder `TestResults/`, recreated for every job. |

### System

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `System.ServerUri` | `https://ci.example.internal/` | yes | Public URL of the server: `MZ_PUBLIC_URL` with one trailing `/`. |
| `System.Project` | `retail` | yes | Project name. |
| `System.ProjectId` | `3` | yes | Project id. Not set yet. |
| `System.DefinitionId` | `7` | yes | Pipeline id. |
| `System.JobId` | `901` | no¹ | Id of the running job instance: one per job, matrix leg or parallel slot, as in the run timeline ([api/rest.md](api/rest.md#get-apirunsidtimeline)). |
| `System.JobName` | `Compile` | no¹ | Name of the running job. A matrix leg or parallel slot has its job's name. |
| `System.JobDisplayName` | `Compile the app` | no¹ | `displayName` of the running job. Not set yet. |
| `System.JobAttempt` | `1` | no¹ | Attempt number of the job, starting at 1. Always `1` today: a stage rerun (since M14e) gives its jobs new rows with a higher `attempt` in the run timeline, but this variable is not set from it yet. The attempt of the run is `run.attempt` in the job message ([api/agent-protocol.md](api/agent-protocol.md#fields)). |
| `System.JobPositionInPhase` | `2` | no¹ | Position of this copy among matrix legs or parallel slots, starting at 1. Set for matrix legs and parallel slots only. |
| `System.TotalJobsInPhase` | `4` | no¹ | Number of matrix legs or parallel slots of the job. Set for matrix legs and parallel slots only. |
| `System.StageName` | `Build` | no¹ | Name of the running stage. |
| `System.StageAttempt` | `1` | no¹ | Attempt number of the stage, starting at 1. Always `1` today: a stage rerun (since M14e) is a new attempt of the stage in the run timeline, but this variable is not set from it yet. |
| `System.PhaseName` | `Compile` | no¹ | Name of the job as declared in YAML, shared by its matrix legs and parallel slots. TBD: confirm. Not set yet. |
| `System.PlanId` | `1234` | no¹ | Id of the run's plan: the run id. |
| `System.HostType` | `build` | No | Kind of run that hosts the step. Not set yet. |
| `System.TaskInstanceId` | `6f1c…` | No | Id of the current step instance in the run timeline. Not set yet. |
| `System.TimelineId` | `9d2e…` | No | Id of the run's timeline. Not set yet. |
| `System.ArtifactsDirectory` | `D:\ci\_work\7\a` | No | Default download folder of the build-artifact download tasks. Same folder as `Build.ArtifactStagingDirectory`. |
| `System.DefaultWorkingDirectory` | `D:\ci\_work\7\s` | no¹ | The sources folder `s/`, or the folder of the checkout with `workspaceRepo: true`, for the steps after it. Relative script paths of the script tasks start here. |
| `System.AccessToken` | `***` | no | Short-lived token scoped to the job. Not set yet (post-v1): v1 keeps the job token for the agent's own calls. |
| `System.Debug` | `false` | yes | `true` keeps `##[debug]` lines in the log; otherwise the agent drops them. The one predefined name `task.setvariable` may set. |
| `System.PullRequest.PullRequestId` | `57` | yes | Pull request number (the merge request's `iid` on `gitlab`). Pull-request runs only. |
| `System.PullRequest.SourceBranch` | `refs/heads/feature/login` | yes | Pull request source branch, as a full ref. In a fork pull request, the branch is in the fork. |
| `System.PullRequest.SourceCommitId` | `3c8d51fa…` (40 hex chars) | yes | Head commit of the pull request, which the run builds. Pull-request runs only. The run's status is reported on this commit ([git-hosts.md](git-hosts.md#51-what-is-reported)). |
| `System.PullRequest.TargetBranch` | `refs/heads/main` | yes | Pull request target branch, as a full ref. |
| `System.PullRequest.IsFork` | `False` | yes | `True` when the source branch is in a fork. Such a run waits until a user authorizes it, and gets no secrets ([security.md](security.md#pull-requests-from-forks)). |

¹ The template-safe set includes `System.*`, but these values belong to a job, stage or attempt
that does not exist yet while the pipeline compiles. The server sets them when it dispatches the
job, or the agent when it prepares it; `${{ }}` reads them as empty.

### Environment

Set in deployment jobs only (see [yaml-reference.md](yaml-reference.md#deployment-jobs)).

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Environment.Name` | `production` | no | Environment name. |
| `Environment.Id` | `5` | no | Environment id. Not set yet: it needs an environment lookup when the job starts. |
| `Environment.ResourceName` | `web-01` | no | Target resource of this dispatch, in its lifecycle and outcome hook dispatches. For a `pool` target, the agent's name. `virtualMachine` and `pool` targets only. |
| `Environment.ResourceId` | `12` | no | Id of the target resource. For a `pool` target, the id of the pool resource, the same for every agent of the pool. `virtualMachine` and `pool` targets only. |

### Strategy

Set in deployment jobs (see [deployment-strategies.md](deployment-strategies.md)). Not set in
other jobs, matrix and parallel jobs included.

| Name | Example value | Compile time | Description |
|---|---|---|---|
| `Strategy.Name` | `rolling` | no | `runOnce` or `rolling`. |
| `Strategy.CycleName` | `Iteration` | no | Set by the agent per step, from the hook that holds the step: `PreIteration` in `preDeploy`; `Iteration` in `deploy`, `routeTraffic` and `postRouteTraffic`; `PostIteration` in `on.failure` and `on.success`. The batch does not change it. |

### Resources

Not set yet: v1 does not publish resource variables, and the `resources.` prefix is reserved.
The design: read them as `$(resources.pipeline.api.runID)` or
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

1. matrix leg variables (for that leg)
2. job `variables`
3. stage `variables`
4. root `variables`
5. queue-time variables
6. pipeline-settings variables

The predefined variables the server sets rank above all of them. A user variable never replaces
one:

- In YAML, a variable name that starts with `Build.`, `System.`, `Agent.`, `Environment.`,
  `Strategy.`, `Pipeline.` or `resources.` (any letter case) is a compile error. `System.Debug` is
  the one exception.
- A queue-time or pipeline-settings variable named like a predefined variable that the server
  sets, compared in any letter case, is dropped when the job receives its variables.

Inside one block, entries apply in the order written, so a later entry with the same name wins.
`$[ ]` values are evaluated in that order too, when the job starts, and see the variables merged
before them.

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

A `group` entry acts as name and value entries at its position in a list-form block: a later
entry with the same name wins over the group's variable, and the group's variable wins over an
earlier one. A deeper scope overrides it as it overrides any variable.

## Secret variables

A secret is a variable whose value is encrypted at rest and masked in logs. Secrets come from
[variable groups](#variable-groups), `task.setvariable ...;isSecret=true`, and `task.setsecret`. Pipeline-settings variables cannot be secret
(TD-66).

Rules:

- Secrets are **never** mapped to process environment variables automatically. Map each one
  explicitly in the step's `env`.
- `$(secretName)` macros in inputs work; the value is masked in the log.
- Every log line is masked as `***` on the agent, and the server masks every text an agent sends
  again before it stores it ([security.md](security.md#5-masking-pass-2-server)). Base64 and
  URL-encoded forms of the value are masked too; a substring or another encoding is not
  (TD-03).
- A value marked secret at runtime is masked from the setter line on: the line with the
  `task.setvariable` or `task.setsecret` command is masked too.
- A variable once secret stays secret. A new value set without `isSecret` is masked from the
  end of the step that set it.
- Secrets are never written into the plan, the timeline or the audit log, and are not available
  to `${{ }}`.
- A job receives only the secrets it references: those of the groups named at its pipeline,
  stage or job level, and the secret outputs it maps from the jobs it depends on. The server adds
  them when an agent claims the job. A job of a run from a fork receives none, and its
  `$(secretName)` stays as written.
- Secrets are not available to conditions or to the server's own `$(…)` expansion: a condition
  that reads a secret variable compares a placeholder, not the value, and a pool name leaves
  `$(secretName)` as written, and a `pool: server` `HttpRequest@1` input that uses it fails the
  step.
- Map a secret as a whole value. `T: $[ variables.S ]` makes `T` the same secret, but a value that
  only contains a secret, such as `$[ format('{0}-x', variables.S) ]` or
  `$[ upper(variables.S) ]`, fails the job.
- A variable name that starts with `secret` (any case) is rejected in YAML. Runtime
  `task.setvariable` does not check it.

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
2. Replace each character other than `A-Z`, `0-9` and `_` with `_`, so `.`, `-` and a space
   all become `_`.

When two variables map to the same name, the one whose name sorts last (ignoring case) wins, the
same way every time. On Windows environment names ignore case.

| Variable | Environment variable |
|---|---|
| `Build.SourcesDirectory` | `BUILD_SOURCESDIRECTORY` |
| `System.PullRequest.TargetBranch` | `SYSTEM_PULLREQUEST_TARGETBRANCH` |
| `System.PullRequest.SourceCommitId` | `SYSTEM_PULLREQUEST_SOURCECOMMITID` |
| `dotnetConfiguration` | `DOTNETCONFIGURATION` |
| `resources.pipeline.api.runID` | `RESOURCES_PIPELINE_API_RUNID` |

The agent builds each step's environment in this order: the agent's own environment, then mapped
non-secret variables, then the step's `env` mapping with its `$(var)` macros expanded, then
`PATH` prepends from `task.prependpath`, the latest first. A step `env` key with the
same name as a mapped variable therefore wins.

A step that runs in a container (since 2026-10-29) starts from the image's `PATH` instead of the
agent's own environment; the mapped variables, the step's `env` and the prepends follow in the same
order, and reach the container by name through `docker exec -e`, never as arguments. The folder
variables hold the same paths there, because the agent mounts its folders at their own paths
([agents.md](agents.md#container-jobs)).

Some tasks set environment variables for the later steps of the job, such as the feed sign-in tasks
and `SshKeySetup@1`. They come after the mapped variables and before the step's `env`, so the step's
`env` wins over them.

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

A variable is never mapped onto a name that makes a shell, an interpreter, git or docker run code
or send traffic elsewhere. The step gets the warning `no variable was mapped to the environment
variable <NAME>: only a step's env: may set it`, once per name. The names:

- `PATH`, `PATHEXT`, `COMSPEC`, `BASH_ENV`, `ENV`, `SHELLOPTS`, `BASHOPTS`, `PS4`
- `NODE_OPTIONS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `NODE_EXTRA_CA_CERTS`
- `PYTHONSTARTUP`, `PYTHONWARNINGS`, `PYTHONPATH`, `PYTHONHOME`, `BROWSER`, `PERL5OPT`,
  `PERL5LIB`, `RUBYOPT`, `JAVA_TOOL_OPTIONS`, `_JAVA_OPTIONS`, `JDK_JAVA_OPTIONS`, `PSMODULEPATH`
- `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`, `SSL_CERT_DIR`,
  `CURL_CA_BUNDLE`, `REQUESTS_CA_BUNDLE`
- every name that starts with `LD_`, `DYLD_`, `GIT_` or `DOCKER_`, so no variable points the agent's `docker` CLI at another daemon

A step's `env:` can still set any of them.

## Output variables

An output variable is set by a named step and read by later steps, later jobs or later stages.

Set it with `isOutput=true` in a step that has a `name`:

```yaml
- bash: echo "##mz[task.setvariable variable=packageName;isOutput=true]MyApp.zip"
  name: meta
```

Tasks declare outputs in their manifest (for example `IISSiteDeploy@1` sets `backupFile`, and
`ArtifactDownload@1` sets `runId`). They are read the same way.

| Reader | Syntax |
|---|---|
| A later step, same job | `$(meta.packageName)` |
| A job in the same stage | `$[ dependencies.<job>.outputs['meta.packageName'] ]` |
| A job in a later stage | `$[ stageDependencies.<stage>.<job>.outputs['meta.packageName'] ]` |
| From one matrix leg | key form `<leg>.<step>.<var>`, for example `dependencies.Test.outputs['linux.meta.packageName']` |
| From a deployment job | key forms `<job>.<step>.<var>` and `<hook>_<resource>.<step>.<var>`, with the hook's Plan name such as `deploy` or `onFailure` (see [expressions.md](expressions.md#deployment-job-output-keys)) |

The reader must name the job, or the job's stage, in its `dependsOn`: only direct dependencies
are visible ([expressions.md](expressions.md#dependencies-and-stagedependencies)). The agent
reports a job's non-secret output variables when it completes, and the server stores them with
the dispatch. A secret output variable reaches a later job that maps it, as a secret of that
job: the server adds its value when an agent claims the job, never to the stored job message. A
job that does not map it receives nothing.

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
      - bash: echo "##mz[task.setvariable variable=semver;isOutput=true]1.4.$(Build.BuildId)"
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
job only. An output variable is readable in its own job only as `$(<step>.<name>)`, not as plain
`$(name)`. A step without a `name` that sets `isOutput=true` sets a plain variable instead, with
a warning.

`task.setvariable` refuses, with a warning, a variable the YAML marked `readonly: true`, one an
earlier step set with `isReadOnly=true`, and every predefined name: those that start with
`Agent.`, `Build.`, `System.` (except `System.Debug`), `Pipeline.`, `Environment.`, `Strategy.`
or `resources.`. It also refuses a name that maps to the same environment variable as one of
these (such as `BUILD_SOURCESDIRECTORY`). A step that is not a plugin task cannot change a secret
that the pipeline or an earlier step set, nor set a name that maps to `MZ_`
([logging-commands.md](logging-commands.md#tasksetvariable)). Variables set by a step take effect
when the step ends, from its last attempt.

## Variable groups

A variable group is a named set of variables kept in the library of one project. Values marked
secret are encrypted. Users with `variablegroups.create`, `variablegroups.edit` and `variablegroups.delete` manage groups through `/api/variable-groups`
([api/rest.md](api/rest.md#apivariable-groups), [rbac.md](rbac.md)); no route shows a secret
value.

Use a group with the list form of `variables`:

```yaml
variables:
  - group: docker-api-secrets
  - name: image
    value: registry.internal/acme/orders-api
```

- Group values are not available to `${{ }}`: the compiler sees only the group's name.
- A run is refused when the pipeline's project has no group of that name, compared in any
  letter case, with a diagnostic that names it. A group of another project cannot be used.
- Plain values join the job's variables when the job starts; secret values are added when an
  agent claims it. A rerun therefore uses the group's current values. A group deleted after
  the run started fails each job that names it and has not started yet, with an issue naming the
  group.
- Secret values in a group follow the [secret rules](#secret-variables).
- Any pipeline of the group's project, on any branch, may use it, and environment checks do not
  gate it (TD-64).

## Queue-time and pipeline-settings variables

**Queue-time variables** are name/value pairs sent when a run is queued manually (the
`variables` field of the queue request; see [api/rest.md](api/rest.md)).

```http
POST /api/projects/retail/pipelines/7/runs
{ "branch": "refs/heads/main",
  "parameters": { "maxParallel": "2" },
  "variables": { "logLevel": "debug" } }
```

**Pipeline-settings variables** are stored with the pipeline on the server, set by users with
`pipelines.create`.

Pipeline-settings variables are set at registration (`settings.variables` in
`POST /api/projects/{p}/pipelines`). They cannot be edited yet: no endpoint changes them. Their
values are never returned by the API. They cannot be secret (TD-66).

Both rank **below** every YAML scope. A queue-time value cannot override a variable that the
YAML defines; use a runtime parameter for values that users must be able to change.

- A queue-time variable is used only when the pipeline declares its name: in the pipeline settings,
  in the YAML `variables` that apply to the job, or in a variable group they name. Any other name is
  dropped without a message when the job starts, also `System.Debug`. Because YAML and groups rank
  higher, a queue-time value in practice replaces only a pipeline-settings value.
- Replacing a pipeline-settings value at queue time needs `pipelines.edit` on the pipeline, the
  right that edits the pipeline itself: a script may paste such a value in through `$(name)`. A
  queuer without it who names a settings variable, in any letter case, gets `403 forbidden` and no
  run; other names are still allowed.
- Neither kind is a compile-time variable: `${{ }}` and `name` do not see them.
- A queue-time variable named like a predefined variable that the run sets at compile time, such
  as `Build.SourceBranch` (compared in any letter case), is dropped when the run is stored, so a
  request cannot change it. Names of run-time predefined variables, such as `Build.BuildId`, are
  stored, and dropped when a job receives its variables, so the predefined value wins.
- Queue-time variables are stored with the run and never returned by `GET /api/runs/{id}`.

TBD: a per-variable flag that lets a queuer without `pipelines.edit` set a pipeline-settings
variable at queue time.
