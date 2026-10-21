# Pipeline YAML reference

> Status: design specification (Phase A). Not implemented yet.

This page defines every key the platform accepts in a pipeline file (`pipeline.yml` by default)
and in template files, with its type, default and behaviour. Expression syntax is in
[expressions.md](expressions.md) and predefined variables are in [variables.md](variables.md).

## Contents

- [Conventions](#conventions)
- [Root shapes](#root-shapes)
- [Root keys](#root-keys)
- [trigger](#trigger)
- [pr](#pr)
- [schedules](#schedules)
- [resources](#resources)
  - [Repository resources](#repository-resources)
  - [Pipeline resources](#pipeline-resources)
  - [Container resources](#container-resources)
- [parameters](#parameters)
- [variables](#variables)
- [pool](#pool)
- [stages](#stages)
- [jobs](#jobs)
- [Deployment jobs](#deployment-jobs)
- [steps](#steps)
- [templates](#templates)
- [Unsupported keys](#unsupported-keys)

## Conventions

- **Type** column values: `string`, `number`, `boolean`, `list`, `mapping`, `expression` (a
  condition string, see [expressions.md](expressions.md)), or a fixed set of literals such as
  `sequential` \| `runLatest`.
- **Default** `—` means the key has no default. `required` means the compiler rejects the
  construct without it.
- `TBD` marks a value or rule that is not decided yet.
- Every compile diagnostic carries `file:line:col`.
- Task names in examples link to [tasks/README.md](tasks/README.md); each task has its own page,
  for example [tasks/CommandLine.md](tasks/CommandLine.md).

## Root shapes

A pipeline file has exactly one of four root shapes. A file that has two of them (for example
both `stages:` and `jobs:`) is a compile error.

| Root key | Meaning |
|---|---|
| `stages:` | Full form: a list of stages, each with jobs. |
| `jobs:` | One implicit stage that holds the listed jobs. |
| `steps:` | One implicit stage with one implicit job. This shape also accepts the job-level keys (see [jobs](#jobs)). |
| `extends:` | The whole pipeline body comes from a template. See [templates](#templates). |

The implicit stage and the implicit job are both named `__default`. The Plan writes them out under that name.

`stages:` shape:

```yaml
stages:
  - stage: Build
    jobs:
      - job: Compile
        pool: linux-docker-builds
        steps:
          - script: make build
  - stage: Test
    jobs:
      - job: Unit
        pool: linux-docker-builds
        steps:
          - script: make test
```

`jobs:` shape:

```yaml
jobs:
  - job: Lint
    pool: linux-docker-builds
    steps:
      - script: make lint
  - job: Test
    pool: linux-docker-builds
    steps:
      - script: make test
```

`steps:` shape, with job-level keys at the root:

```yaml
pool: linux-docker-builds
timeoutInMinutes: 30
workspace:
  clean: all
steps:
  - bash: ./build.sh
```

`extends:` shape:

```yaml
resources:
  repositories:
    - repository: templates
      type: git
      name: platform/pipeline-templates
      ref: refs/tags/v3.2.0
      endpoint: templates-repo

extends:
  template: pipelines/dotnet-iis.yml@templates
  parameters:
    appName: MyApp
```

## Root keys

These keys sit at the top of the pipeline file, next to the root shape key. `name`, `trigger`,
`pr`, `schedules`, `resources` and `parameters` must be written directly at the root, not inside
a `${{ if }}`, `${{ each }}` or `${{ insert }}`, because the server reads them before templates
expand.

| Key | Type | Default | Notes |
|---|---|---|---|
| `name` | string | TBD | Run-number format. See [Run name format](#run-name-format). |
| `appendCommitMessageToRunName` | boolean | `true` | Appends the commit message to the run's display name. |
| `trigger` | `none` \| list \| mapping | every branch | Push trigger. See [trigger](#trigger). |
| `pr` | `none` \| list \| mapping | TBD | Pull-request trigger. See [pr](#pr). |
| `schedules` | list | — | Cron schedules. See [schedules](#schedules). |
| `parameters` | list | — | Runtime parameters, shown in the queue form. See [parameters](#parameters). |
| `resources` | mapping | — | `repositories`, `pipelines`, `containers`. See [resources](#resources). |
| `variables` | mapping \| list | — | Root-scope variables. See [variables](#variables). |
| `pool` | string \| mapping | — | Pool for every job that does not set one. See [pool](#pool). |
| `lockBehavior` | `sequential` \| `runLatest` | `sequential` | Default for every stage. See below. |
| `stages` \| `jobs` \| `steps` \| `extends` | list \| mapping | — | Exactly one root shape. |

```yaml
name: $(Date:yyyyMMdd)$(Rev:.r)
appendCommitMessageToRunName: false
lockBehavior: sequential
pool: linux-docker-builds
steps:
  - script: echo "Run $(Build.BuildNumber)"
```

### Run name format

`name` sets `Build.BuildNumber`. It is plain text with tokens:

| Token | Expands to | Example result |
|---|---|---|
| `$(Date:yyyyMMdd)` | The run date in the given format. | `20261020` |
| `$(Rev:r)` | A revision counter. It starts at 1 and increases by one for each run whose name, without this token, is the same. Characters around `r` inside the token are kept: `$(Rev:.r)` gives `.3`. | `3` |
| `$(Build.*)` | A predefined `Build` variable, for example `$(Build.SourceBranchName)`. | `main` |

```yaml
name: $(Build.SourceBranchName)-$(Date:yyyyMMdd)$(Rev:.r)   # main-20261020.3
```

TBD: the supported date format letters, the time zone of `Date`, the exact `Rev` reset rule,
whether user variables are allowed in `name`, and the default format when `name` is absent.
A step can change the number later with `build.updatebuildnumber`
(see [logging-commands.md](logging-commands.md)).

### lockBehavior

`lockBehavior` only matters when a stage uses an environment that has an `exclusive_lock` check
(checks are configured on the environment, never in YAML; see
[environments-and-approvals.md](environments-and-approvals.md)).

| Value | When another run holds the lock |
|---|---|
| `sequential` | The stage waits until the lock is released. |
| `runLatest` | Older runs that are waiting for the lock are canceled; the newest run goes next. |

The root value is the default; a stage can override it with its own `lockBehavior`.

## trigger

Push (CI) trigger for the repository that holds the pipeline file. A matching push starts a run
with `Build.Reason` = `IndividualCI` (or `BatchedCI` when batching applies).

Forms:

```yaml
trigger: none                 # never start on push
```

```yaml
trigger: [ main, release/* ]  # list of branch patterns
```

```yaml
trigger:                      # full form
  batch: true
  branches:
    include: [ main, release/* ]
    exclude: [ release/old-* ]
  paths:
    include: [ src/* ]
    exclude: [ docs/*, README.md ]
  tags:
    include: [ v* ]
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `trigger` | `none` \| list \| mapping | every branch | No `trigger` key at all means every branch push starts a run. `none` disables push runs. A list is shorthand for `branches.include`. |
| `batch` | boolean | TBD | When `true`, pushes that arrive while a run is in progress are combined into one later run with `Build.Reason` = `BatchedCI`. Exact batching rules TBD. |
| `branches.include` | list | `*` when only `exclude` is set | Branch name patterns. Wildcards allowed. |
| `branches.exclude` | list | — | Branch name patterns to skip. |
| `paths.include` | list | all paths | Start a run only when the push changes at least one matching path. Paths are relative to the repository root. |
| `paths.exclude` | list | — | Do not start a run when every changed path matches. |
| `tags.include` | list | — | Git tag patterns whose push starts a run. |
| `tags.exclude` | list | — | Git tag patterns to skip. |

TBD: whether `*` matches across `/`, whether full refs (`refs/heads/main`) are accepted next to
short names, the rule when a branch matches both `include` and `exclude`, and whether tag pushes
start runs when `tags` is absent.

When the repository's connection polls (`triggerMode` `poll` or `both`), the same filters apply.
Runs start up to one poll interval later, and pushes within one interval start one run of the
newest SHA ([git-hosts.md](git-hosts.md#34-polling-compared-with-webhooks)).

Repository resources have their own `trigger` (see [Repository resources](#repository-resources)).

## pr

Pull-request trigger. A matching pull request starts a run with `Build.Reason` = `PullRequest`
and sets the `System.PullRequest.*` variables (see [variables.md](variables.md)).

```yaml
pr: none
```

```yaml
pr: [ main ]                  # target-branch patterns
```

```yaml
pr:
  autoCancel: true
  drafts: false
  branches:
    include: [ main, release/* ]
  paths:
    exclude: [ docs/* ]
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `pr` | `none` \| list \| mapping | TBD | Behaviour when the key is absent is TBD. A list is shorthand for `branches.include`. |
| `autoCancel` | boolean | `true` | A new push to the pull request cancels its run that is still in progress. |
| `drafts` | boolean | `true` | When `false`, draft pull requests do not start runs. |
| `branches.include` / `branches.exclude` | list | `*` when only `exclude` is set | Patterns matched against the pull request's **target** branch. |
| `paths.include` / `paths.exclude` | list | all paths | Same rules as in [trigger](#trigger). |

Webhooks and polling start the same pull request runs. Path filters always use the whole pull
request diff, from the merge base with the target branch to the head commit
([git-hosts.md](git-hosts.md#34-polling-compared-with-webhooks)). A pull request that matches
`branches` but is excluded by its path filters starts no run. When the connection reports status,
it gets a neutral-pass status instead ([git-hosts.md](git-hosts.md#52-when-statuses-are-posted)).

TBD: the secret and approval policy for runs from forks (`System.PullRequest.IsFork` = `True`).

## schedules

Cron schedules. A scheduled run has `Build.Reason` = `Schedule`.

```yaml
trigger: none
schedules:
  - cron: '30 18 * * 0'         # Sundays 18:30 UTC
    displayName: Weekly maintenance
    branches:
      include: [ main ]
    always: true
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `cron` | string | required | Five fields (minute, hour, day of month, month, day of week), always UTC. TBD: which operators (`,` `-` `/`) are accepted. |
| `displayName` | string | — | Label shown in the UI. |
| `branches.include` / `branches.exclude` | list | TBD | Branches the schedule runs on. |
| `batch` | boolean | TBD | Meaning TBD. |
| `always` | boolean | `false` | `false` skips the scheduled run when there are no new commits since the last scheduled run. `true` runs every time. |

TBD: from which branch's copy of `pipeline.yml` the server reads the schedule list.

## resources

`resources` declares external things a run uses: other repositories, other pipelines' runs, and
container images.

```yaml
resources:
  repositories: [ ... ]
  pipelines: [ ... ]
  containers: [ ... ]
```

`resources.builds`, `resources.packages` and `resources.webhooks` are rejected
(see [Unsupported keys](#unsupported-keys)).

### Repository resources

`resources.repositories[]` declares extra git repositories. Use them for template references
(`template: path@alias`) and for `checkout: <alias>` steps.

```yaml
resources:
  repositories:
    - repository: templates
      type: git
      name: platform/pipeline-templates
      ref: refs/tags/v3.2.0
      endpoint: templates-repo

steps:
  - checkout: self
  - checkout: templates
    path: templates
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `repository` | string | required | Alias used by `@alias` and `checkout: <alias>`. Must not be `self` or `none`, which `checkout` uses. |
| `type` | `git` \| `github` \| `gitlab` | `git` | With `type: git`, the kind of the service connection in `endpoint` decides the git host. |
| `name` | string | required | Repository path on the git host, for example `platform/pipeline-templates`. |
| `ref` | string | `refs/heads/main` | Branch, tag or 40-character commit SHA. `${{ }}` is allowed here. |
| `endpoint` | string | — | Name of the service connection that gives access to the repository. Optional: without it, the server picks the connection that serves the repository. |
| `trigger` | `none` \| list \| mapping | — | Pushes to this repository can start a run. Shape TBD (expected to follow root [trigger](#trigger)). The `Build.Reason` for such runs is TBD. |

Pinning: at compile time the server resolves every `ref` to a commit SHA on its mirror and
stores it on the run. Every checkout and template read in that run uses the pinned SHA, and a
redeploy reuses it (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md)).

`ref` from a parameter:

```yaml
parameters:
  - name: templatesRef
    type: string
    default: refs/tags/v3.2.0

resources:
  repositories:
    - repository: templates
      type: git
      name: platform/pipeline-templates
      ref: ${{ parameters.templatesRef }}
      endpoint: templates-repo
```

Each repository resource exposes these variables:
`resources.repositories.<alias>.name`, `.ref`, `.type`, `.id`, `.url`, `.version`
(see [variables.md](variables.md#resources)).

### Pipeline resources

`resources.pipelines[]` declares another pipeline whose runs this pipeline consumes, and can
start this pipeline when that pipeline finishes. Such a run has `Build.Reason` =
`ResourceTrigger`.

```yaml
resources:
  pipelines:
    - pipeline: api
      source: orders-api
      trigger:
        branches:
          include: [ main ]
        stages: [ Deploy_production ]

steps:
  - download: api
    artifact: migrations
  - bash: ls $(Pipeline.Workspace)/api/migrations
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `pipeline` | string | required | Alias. Used by `download: <alias>` and the `resources.pipeline.<alias>.*` variables. |
| `source` | string | required | Name of the source pipeline. |
| `project` | string | current project | Project of the source pipeline. |
| `version` | string | TBD | A specific run of the source pipeline to consume. TBD: run number or run id, and which run is used when `version` is absent. |
| `branch` | string | TBD | Branch used to pick the run when the run was not started by this resource's trigger. |
| `tags` | list | — | Run tags the picked run must carry. |
| `trigger` | `true` \| mapping | — | `true` starts this pipeline whenever a source run completes. No `trigger` means no automatic runs. |
| `trigger.enabled` | boolean | TBD | Turns the trigger on or off without deleting it. |
| `trigger.branches.include` / `.exclude` | list | — | Branch filter on the source run. |
| `trigger.stages` | list | — | Stages of the source run that must complete first. TBD: complete or complete successfully. |
| `trigger.tags` | list | — | Tags the source run must carry. |

Each pipeline resource exposes `resources.pipeline.<alias>.runID`, `.runName`, `.pipelineName`,
`.sourceBranch`, `.sourceCommit` and more (full list TBD; see
[variables.md](variables.md#resources)). Artifacts of the resource run download to
`$(Pipeline.Workspace)/<alias>/<artifact>`.

### Container resources

> **Post-v1** (deferred 2026-10-21, see [roadmap](roadmap.md#post-v1-deferred-2026-10-21)). In v1 the compiler rejects this key with a "not supported yet" error. The design below is kept so v1 leaves room for it.

`resources.containers[]` declares container images for container jobs (`container`) and service
containers (`services`). Container jobs run on Linux agents with Docker; Windows container jobs
are a later milestone.

```yaml
resources:
  containers:
    - container: dotnet-sdk
      image: registry.internal/mirror/dotnet-sdk:8.0
      endpoint: internal-registry
    - container: postgres-test
      image: registry.internal/mirror/postgres:16
      endpoint: internal-registry
      env:
        POSTGRES_PASSWORD: $(TestDbPassword)
      ports: [ '5432:5432' ]
      options: --health-cmd "pg_isready" --health-interval 5s
      mountReadOnly:
        externals: true
        tasks: true
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `container` | string | required | Alias used by job `container`, job `services` and step `target`. |
| `image` | string | required | Image reference. |
| `endpoint` | string | — | Registry service connection. The agent logs in with `docker login --password-stdin`. |
| `env` | mapping | — | Environment variables for the container. `$(var)` macros are expanded. |
| `ports` | list | — | Port mappings in `docker` CLI form. |
| `volumes` | list | — | Volume mappings in `docker` CLI form (`host:container`). |
| `options` | string | — | Extra flags passed to the container create command. |
| `mapDockerSocket` | boolean | TBD | Mounts the host's Docker socket into the container. |
| `mountReadOnly.work` | boolean | `false` | Work folder, mounted at `/__w`. |
| `mountReadOnly.externals` | boolean | `true` | Agent externals (node24), mounted at `/__a/externals`. |
| `mountReadOnly.tools` | boolean | TBD | Tools folder (`Agent.ToolsDirectory`). Mount point TBD. |
| `mountReadOnly.tasks` | boolean | `true` | Task bundles, mounted at `/__a/tasks`. |

`${{ }}` is allowed inside `resources.containers`.

## parameters

`parameters` declares typed values that are fixed at compile time. At the root of a pipeline
file they are **runtime parameters**: the queue form shows them and the run request carries their
values. At the top of a template file they are **template parameters**: the caller passes them
with `parameters:`.

```yaml
parameters:
  - name: maxParallel
    displayName: Servers updated at a time
    type: string
    default: '1'
    values: [ '1', '2', '25%', '50%' ]
  - name: runTests
    displayName: Run tests
    type: boolean
    default: true
  - name: targetRegion          # no default: required in the queue form
    type: string
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `name` | string | required | Referenced as `${{ parameters.<name> }}`. |
| `displayName` | string | `name` | Label in the queue form. |
| `type` | see table below | `string` | |
| `default` | any (matches `type`) | — | No `default` makes the parameter required. |
| `values` | list | — | Allowed values. A value outside the list is a compile error. |

Types:

| Type | Holds | Example value |
|---|---|---|
| `string` | Text. | `'1'` |
| `number` | A number. | `3` |
| `boolean` | `true` or `false`. | `true` |
| `object` | Any YAML value: mapping, list or scalar. | `[ { name: staging, tags: iis } ]` |
| `step` | One step. | `{ script: make test }` |
| `stepList` | A list of steps. | `[ { script: make }, { script: make test } ]` |
| `job` | One job. | `{ job: Lint, steps: [ ... ] }` |
| `jobList` | A list of jobs. | |
| `deployment` | One deployment job. | |
| `deploymentList` | A list of deployment jobs. | |
| `stage` | One stage. | |
| `stageList` | A list of stages. | |
| `stringList` | A list of strings. Allowed **only** for root runtime parameters. | `[ eu, asia ]` |

Rules:

- Parameters exist only at compile time. Read them with `${{ parameters.x }}`
  (see [expressions.md](expressions.md)).
- The compiler checks every template call: value types, membership in `values`, missing required
  parameters, and unknown parameter names. Each failure is a compile error with `file:line:col`.
- A root parameter with no `default` must be filled in the queue form. A run that does not set
  it, such as a triggered run, fails to compile with an error at the parameter's declaration.

Template with `object` and `stepList` parameters:

```yaml
# steps/with-timing.yml
parameters:
  - name: steps
    type: stepList
    default: []
  - name: extraEnv
    type: object
    default: {}

steps:
  - bash: echo "##[section]start $(date -u +%FT%TZ)"
  - ${{ each step in parameters.steps }}:
    - ${{ each pair in step }}:
        ${{ pair.key }}: ${{ pair.value }}
      env:
        ${{ insert }}: ${{ parameters.extraEnv }}
  - bash: echo "##[section]end $(date -u +%FT%TZ)"
```

Caller:

```yaml
steps:
  - template: steps/with-timing.yml@templates
    parameters:
      steps:
        - script: make test
          displayName: Tests
      extraEnv:
        LOG_LEVEL: debug
```

Root `stringList` parameter:

```yaml
parameters:
  - name: regions
    type: stringList
    default: [ kul ]
    values: [ kul, sin, bkk ]

steps:
  - ${{ each region in parameters.regions }}:
    - script: ./deploy.sh ${{ region }}
```

## variables

`variables` sets named string values. It is allowed at the root, on a stage and on a job. There
are two forms, and one block cannot mix them.

Map form:

```yaml
variables:
  dotnetConfiguration: Release
  isMain: ${{ eq(variables['Build.SourceBranch'], 'refs/heads/main') }}
```

List form:

```yaml
variables:
  - name: dotnetConfiguration
    value: Release
    readonly: true
  - group: docker-api-secrets
  - template: variables/common.yml@templates
    parameters:
      configuration: Release
```

List item keys:

| Key | Type | Default | Notes |
|---|---|---|---|
| `name` | string | required with `value` | Variable name. Names that start with `secret` are rejected (see [variables.md](variables.md#secret-variables)). |
| `value` | string | `''` (empty) | May use `${{ }}` (compile time) or be a whole `$[ ]` (runtime). |
| `readonly` | boolean | `false` | The variable cannot be overwritten later, for example by `task.setvariable`. |
| `group` | string | — | Pulls in every variable of a library variable group. Values load at runtime. |
| `template` | string | — | A variable template: `file.yml` or `file.yml@alias`. |
| `parameters` | mapping | — | Parameters for `template`. |

Variable template file:

```yaml
# variables/common.yml
parameters:
  - name: configuration
    type: string
    default: Release

variables:
  - name: dotnetConfiguration
    value: ${{ parameters.configuration }}
  - name: isMain
    value: ${{ eq(variables['Build.SourceBranch'], 'refs/heads/main') }}
```

Runtime value with `$[ ]` (must be the whole value):

```yaml
variables:
  semver: $[ dependencies.Version.outputs['calc.semver'] ]
  patch: $[ counter(variables['Build.SourceBranchName'], 0) ]
```

Precedence, highest first: **job > stage > root > queue-time > pipeline settings**. A variable set
in YAML therefore wins over a queue-time value of the same name. Secret handling, output
variables, environment-variable mapping and groups are in [variables.md](variables.md).

## pool

`pool` picks where a job runs. It is allowed at the root, on a stage, on a job, and on a
deployment hook. A job without `pool` uses its stage's `pool`, then the root `pool`. If no level
sets one, the compiler reports that the pool cannot be resolved. TBD: whether a server-wide
default pool exists.

Forms:

```yaml
pool: linux-docker-builds               # pool name
```

```yaml
pool:
  name: linux-docker-prod
  demands:
    - psql                              # capability must exist
    - Agent.OS -equals Linux            # capability must equal the value
```

```yaml
pool: server                            # agentless: runs on the server
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `pool` | string \| mapping \| `server` | inherited | A string is the pool name. `server` makes the job agentless. |
| `name` | string | required in mapping form | Pool name. `$(var)` macros are expanded, for example matrix variables. |
| `demands` | list | — | Each entry is `cap` (the agent has capability `cap`) or `cap -equals value` (the capability has exactly that value). |
| `vmImage` | — | — | Rejected. There are no hosted agents. |

Demands are matched against each agent's capabilities: the detected ones plus user capabilities
set with `ci-agent configure --capability key=value` or in the UI (see [agents.md](agents.md)).
Some tasks add demands on their own; for example `BashScript@1` on Windows adds a `bash` demand. TBD:
whether `-equals` is case-sensitive, and the list of detected capabilities.

`pool: server` jobs run server tasks only: `ManualApproval@1`, `Wait@1` and `HttpRequest@1`
(see [tasks/README.md](tasks/README.md)).

```yaml
jobs:
  - job: Approve
    pool: server
    timeoutInMinutes: 120
    steps:
      - task: ManualApproval@1
        inputs:
          approvers: dba-team
          instructions: Confirm the maintenance window.
          onTimeout: reject
      - task: Wait@1
        inputs:
          delayForMinutes: 5
```

Pool from a matrix variable:

```yaml
jobs:
  - job: Test
    strategy:
      matrix:
        linux: { poolName: linux-docker-builds }
        windows: { poolName: windows-builds }
    pool: $(poolName)
    steps:
      - script: npm test
```

## stages

A stage groups jobs. Stages run in order by default.

```yaml
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - script: make
  - stage: Deploy_staging
    dependsOn: Build
    condition: and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/main'))
    lockBehavior: sequential
    jobs:
      - job: Push
        steps:
          - script: ./deploy.sh staging
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `stage` | string | required | Stage name, unique in the pipeline (compared without case). Letters, digits and `_`, not starting with a digit. |
| `displayName` | string | `stage` | Label in the UI. |
| `dependsOn` | string \| list | the previous stage | `[]` means no dependencies, so the stage starts in parallel with the first ones. |
| `condition` | expression | `succeeded()` | See [expressions.md](expressions.md#default-condition-rules). |
| `variables` | mapping \| list | — | Stage-scope variables. |
| `pool` | string \| mapping | root `pool` | Default pool for the stage's jobs. |
| `jobs` | list | required | Jobs and deployment jobs. At most 256 jobs per stage. |
| `lockBehavior` | `sequential` \| `runLatest` | root value | See [lockBehavior](#lockbehavior). |
| `trigger` | `manual` \| `automatic` | `automatic` | `manual`: the stage waits until a user starts it. |
| `isSkippable` | boolean | TBD | Whether a user may skip the stage. UI behaviour TBD. |
| `templateContext` | mapping | — | Free-form data carried with the stage, for `extends` templates to read. Details TBD. |
| `template` | string | — | Stage template reference instead of an inline stage. See [templates](#templates). |
| `parameters` | mapping | — | Parameters for `template`. |

Fan-out and fan-in:

```yaml
stages:
  - stage: Build
    jobs: [ { job: Compile, steps: [ { script: make } ] } ]
  - stage: TestLinux
    dependsOn: Build
    jobs: [ { job: T, steps: [ { script: make test } ] } ]
  - stage: TestWindows
    dependsOn: Build
    jobs: [ { job: T, pool: windows-builds, steps: [ { script: make test } ] } ]
  - stage: Publish
    dependsOn: [ TestLinux, TestWindows ]
    jobs: [ { job: P, steps: [ { script: make publish } ] } ]
```

Manual stage:

```yaml
  - stage: Cleanup
    trigger: manual
    jobs:
      - job: Purge
        steps:
          - script: ./purge.sh
```

Stage from a template:

```yaml
stages:
  - template: stages/deploy-docker.yml@templates
    parameters:
      environment: staging
      tags: docker
      strategy: runOnce
```

## jobs

A job is a list of steps that runs on one agent (or on the server for `pool: server`). Jobs in a
stage run in parallel unless `dependsOn` orders them.

```yaml
jobs:
  - job: Compile
    displayName: Compile the app
    pool:
      name: linux-docker-builds
      demands: [ docker ]
    timeoutInMinutes: 30
    container: dotnet-sdk
    services:
      db: postgres-test
    workspace:
      clean: outputs
    variables:
      dotnetConfiguration: Release
    steps:
      - checkout: self
        fetchDepth: 0
      - script: dotnet test -c $(dotnetConfiguration)
        env:
          ConnectionStrings__Db: Host=db;Username=postgres;Password=$(TestDbPassword)
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `job` | string | required | Job name, unique in the stage (compared without case). Letters, digits and `_`, not starting with a digit. |
| `displayName` | string | `job` | Label in the UI. |
| `dependsOn` | string \| list | none | Jobs in the same stage that must finish first. |
| `condition` | expression | `succeeded()` | See [expressions.md](expressions.md#default-condition-rules). |
| `continueOnError` | boolean | `false` | A failed job reports `SucceededWithIssues`, so dependents still see success. |
| `timeoutInMinutes` | number | `60` | `0` means the maximum, 360 minutes. When it passes, the job is canceled. |
| `cancelTimeoutInMinutes` | number | `5` | Time the job gets to stop after a cancel before it is force-failed. |
| `variables` | mapping \| list | — | Job-scope variables. |
| `pool` | string \| mapping | stage, then root `pool` | See [pool](#pool). |
| `strategy.matrix` | mapping | — | Named legs; each leg is a mapping of variables. One copy of the job per leg. |
| `strategy.maxParallel` | number | all legs | Most legs running at the same time. The Plan writes the leg count when it is not set. |
| `strategy.parallel` | number | — | Runs N identical copies (slots) of the job. |
| `container` | string | — | **Post-v1.** Alias from `resources.containers`. All steps run inside it by default. Linux agents only. Inline container definitions TBD. |
| `services` | mapping | — | **Post-v1.** `name: containerAlias`. Each service starts on the job network with `name` as its host name. |
| `workspace.clean` | `outputs` \| `resources` \| `all` | — | What to delete before the job starts. See below. |
| `steps` | list | required | See [steps](#steps). |
| `templateContext` | mapping | — | Free-form data for `extends` templates. Details TBD. |
| `uses` | any | — | Parsed and ignored, with one warning. |
| `template` | string | — | Job template reference instead of an inline job. |
| `parameters` | mapping | — | Parameters for `template`. |

`workspace.clean` values. The workspace is `_work/<pipelineId>/` with `s/` (sources), `a/`
(staging) and `b/` (binaries). Staging is recreated for every run anyway.

| Value | Deletes (proposed, TBD) |
|---|---|
| `outputs` | The binaries folder `b/`. |
| `resources` | The sources folder `s/` and its checkouts. |
| `all` | The whole job workspace. |

### Matrix

```yaml
jobs:
  - job: Test
    strategy:
      matrix:
        linux_node24: { poolName: linux-docker-builds, nodeVersion: '20' }
        linux_node22: { poolName: linux-docker-builds, nodeVersion: '22' }
        windows_node24: { poolName: windows-builds, nodeVersion: '20' }
      maxParallel: 2
    pool: $(poolName)
    steps:
      - script: node --version && npm ci && npm test
```

Each leg's variables are job variables for that copy. The compiler checks the matrix shape (each
leg is a mapping of scalar values). Leg names follow the job name rules: letters, digits and
`_`, not starting with a digit. TBD: how other jobs reference one leg, and precedence between leg
variables and job `variables`.

### Parallel slots

```yaml
jobs:
  - job: Shard
    strategy:
      parallel: 4
    steps:
      - bash: ./run-tests.sh --shard $(System.JobPositionInPhase) --of $(System.TotalJobsInPhase)
```

### Job kinds

| Kind | How you get it | Runs |
|---|---|---|
| job | `job:` with an agent pool | One dispatch per matrix leg or parallel slot, on any matching agent. |
| server job | `job:` with `pool: server` | On the server: `ManualApproval@1`, `Wait@1`, `HttpRequest@1`. |
| deployment | `deployment:` | See [Deployment jobs](#deployment-jobs). |

## Deployment jobs

A deployment job deploys to an **environment**. It has the job keys except `steps`, `strategy`
is the deployment strategy, and it adds `environment`. Checks such as approvals, branch control
and locks are configured on the environment on the server, never in YAML
(see [environments-and-approvals.md](environments-and-approvals.md)).

```yaml
jobs:
  - deployment: DeployIIS
    displayName: IIS production
    environment:
      name: production
      resourceType: virtualMachine
      tags: iis,web
    strategy:
      rolling:
        maxParallel: '25%'
        preDeploy:
          steps:
            - powershell: Write-Host "Pre-flight on $(Environment.ResourceName)"
        deploy:
          steps:
            - task: IISSiteDeploy@1
              inputs:
                WebSiteName: MyApp
                Package: $(Pipeline.Workspace)/drop/MyApp.zip
        routeTraffic:
          steps:
            - task: IISSiteManage@1
              inputs:
                IISDeploymentType: IISApplicationPool
                ActionIISApplicationPool: StartAppPool
                StartStopRecycleAppPoolName: MyApp
        postRouteTraffic:
          steps:
            - task: HttpRequest@1
              inputs:
                method: GET
                url: http://localhost:8080/health
                expectedStatus: '200'
        on:
          failure:
            steps:
              - powershell: Write-Warning "Rolling back $(Environment.ResourceName)"
          success:
            steps:
              - powershell: Write-Host "$(Environment.ResourceName) is on $(Build.BuildNumber)"
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `deployment` | string | required | Job name, unique in the stage. Same rules as `job`. |
| `environment` | string \| mapping | required | See below. |
| `strategy` | mapping | required | `runOnce` or `rolling`. |
| `displayName`, `dependsOn`, `condition`, `continueOnError`, `timeoutInMinutes`, `cancelTimeoutInMinutes`, `variables`, `pool`, `container`, `services`, `workspace`, `templateContext`, `uses` | | | Same as in [jobs](#jobs). |
| `steps` | — | — | Not allowed. Steps go in the strategy hooks. |
| `strategy.matrix`, `strategy.parallel` | — | — | Not allowed on a deployment. |

### environment

| Form | Example | Meaning |
|---|---|---|
| Name | `environment: staging` | The environment only. No resource targeting. |
| Name and resource | `environment: production.web-01` | One named resource in the environment. |
| Mapping | see table | Full control. |

| Key | Type | Default | Notes |
|---|---|---|---|
| `name` | string | required | Environment name. `${{ }}` allowed. |
| `resourceName` | string | — | One resource by name. |
| `resourceId` | number | — | One resource by id. |
| `resourceType` | `virtualMachine` | — | Targets the environment's VM resources (agents that joined the environment). `Kubernetes` is rejected. |
| `tags` | string | — | Comma-separated. Only resources whose tags include **all** listed tags are targets. List form TBD. |

Targeting:

- **No `resourceType`**: one dispatch runs every lifecycle hook on one agent from the job's
  `pool`.
- **`resourceType: virtualMachine`**: the targets are the environment's resources that match
  `tags`, ordered by name. Each target's hooks run on that target's own agent. If an enabled
  target agent is offline when the job starts, the job fails at once with
  `target offline: <name>`.

```yaml
environment: staging                       # no targets: one pool agent
```

```yaml
environment:
  name: production
  resourceType: virtualMachine
  tags: docker,orders
```

### Strategies

| Key | Type | Default | Notes |
|---|---|---|---|
| `strategy.runOnce` | mapping of hooks | — | All targets at once (the same as `rolling` with `maxParallel: 100%`). |
| `strategy.rolling` | mapping of hooks | — | Targets in batches. |
| `strategy.rolling.maxParallel` | number \| `"x%"` | `1` | Batch size. A percentage is `ceil(targets × x / 100)`. The result is clamped to 1..number of targets. |

`canary` is rejected. Rolling halts on the first failed batch: `on.failure` runs on each failed
target, later batches are marked `Skipped`, and the job fails. After all batches succeed,
`on.success` runs on every target. Full behaviour, including agent loss, is in
[deployment-strategies.md](deployment-strategies.md).

```yaml
strategy:
  runOnce:
    deploy:
      steps:
        - bash: ./deploy.sh
```

```yaml
strategy:
  rolling:
    maxParallel: 2
    deploy:
      steps:
        - bash: ./deploy.sh
    on:
      failure:
        steps:
          - bash: ./rollback.sh
```

### Lifecycle hooks

Each hook is a mapping with `steps` and an optional `pool`.

| Hook | Order | Notes |
|---|---|---|
| `preDeploy` | 1 | Preparation and checks. |
| `deploy` | 2 | Artifacts auto-download here (see below). |
| `routeTraffic` | 3 | Bring the new version into service. |
| `postRouteTraffic` | 4 | Health checks and monitoring. |
| `on.failure` | after a failed lifecycle | Rollback. Runs per failed target. |
| `on.success` | after the whole job succeeds | Runs per target. |

| Hook key | Type | Default | Notes |
|---|---|---|---|
| `steps` | list | required | Same step syntax as jobs. |
| `pool` | string \| mapping | job `pool` | Pool for this hook. Behaviour with `virtualMachine` targets TBD. |

- Hooks 1–4 run in one dispatch per target, in order. A failed hook skips the rest of that
  target's hooks.
- Both strategies accept all six hooks. The compiler rejects unknown hook names. TBD: for a
  deployment without resources, whether `on.failure` and `on.success` run in the same dispatch.

### Artifacts and checkout in deployments

- **Auto-download.** The `deploy` hook first downloads the run's artifacts to
  `$(Pipeline.Workspace)/<artifact>`. Add `- download: none` to the hook's steps to opt out.
  On a redeploy the download points at the historic run
  (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md)).
- **Implicit `checkout: none`.** Deployment hooks do not check out any repository unless a step
  asks for one, for example `- checkout: templates`. A redeploy removes any `checkout: self`.

```yaml
deploy:
  steps:
    - download: none                       # no auto-download
    - checkout: templates
      path: templates
    - bash: $(Pipeline.Workspace)/templates/scripts/linux/docker-deploy.sh
```

Deployment output variables use the key forms `<job>.<step>.<var>` (no resources) and
`<hook>_<resource>.<step>.<var>` (per target). See
[expressions.md](expressions.md#dependencies-and-stagedependencies).

## steps

Steps run in order inside a job. Every shorthand compiles to a task, so all steps share one
execution path.

| Shorthand | Compiles to | Notes |
|---|---|---|
| `script` | `CommandLine@1` | bash on Linux, cmd on Windows. |
| `bash` | `BashScript@1` | On Windows the job gets a `bash` demand. |
| `pwsh` | `PowerShellScript@1` with `pwsh: true` | PowerShell 7+ on every OS. |
| `powershell` | `PowerShellScript@1` | Windows PowerShell 5.1 on Windows, `pwsh` elsewhere. |
| `publish` + `artifact` | `ArtifactPublish@1` | Immutable upload. |
| `download` + `artifact` + `patterns` | `ArtifactDownload@1` | |
| `checkout` | native checkout | Not a catalogue task. |
| `task: Name@1` + `inputs` | the task | |
| `template: steps.yml[@alias]` + `parameters` | expanded inline | See [templates](#templates). |

### script

```yaml
- script: dotnet build -c Release
  displayName: Build
  workingDirectory: src
```

### bash

```yaml
- bash: |
    set -x
    ./build.sh --release
  displayName: Build
  failOnStderr: true
```

### pwsh

```yaml
- pwsh: Get-ChildItem $(Build.ArtifactStagingDirectory)
  displayName: List staging
```

### powershell

```yaml
- powershell: |
    Import-Module WebAdministration
    Get-Website | Format-Table
  errorActionPreference: continue
  ignoreLASTEXITCODE: true
```

### publish

```yaml
- publish: $(Build.ArtifactStagingDirectory)/pkg
  artifact: drop
  displayName: Publish artifact
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `publish` | string | required | Folder or file to upload. Becomes the `targetPath` input. |
| `artifact` | string | required | Artifact name. Publishing the same name twice in a run fails. |

### download

```yaml
- download: current
  artifact: drop
  patterns: '**/*.zip'
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `download` | `current` \| pipeline alias \| `none` | required | `current`: this run. Alias: the run of a [pipeline resource](#pipeline-resources). `none`: opt out of the deployment auto-download. |
| `artifact` | string | all artifacts | Artifact to download. Without it, every artifact of the run is downloaded. |
| `patterns` | string | `**` | File patterns inside the artifact. |

`current` downloads to `$(Pipeline.Workspace)/<artifact>`; a pipeline alias downloads to
`$(Pipeline.Workspace)/<alias>/<artifact>`.

### task

```yaml
- task: FileCopy@1
  displayName: Stage config
  inputs:
    sourceFolder: config
    contents: |
      **/*.json
      !**/local.json
    targetFolder: $(Build.ArtifactStagingDirectory)/config
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `task` | string | required | `Name@Major`. The compiler picks the highest installed `Major.x.y` and pins it in the plan. |
| `inputs` | mapping | — | Task inputs. Names are as listed on each task page and matched case-insensitively. See the task's page under [tasks/](tasks/README.md). |

Plugin tasks use the same syntax (see [plugin-sdk.md](plugin-sdk.md)).

### checkout

```yaml
- checkout: self
  fetchDepth: 0
  clean: true
- checkout: templates
  path: templates
  fetchTags: false
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `checkout` | `self` \| `none` \| alias | required | `self`: the pipeline's repository. `none`: no checkout. An alias: a [repository resource](#repository-resources). |
| `clean` | boolean | TBD | Cleans the working tree before fetching. |
| `fetchDepth` | number | TBD | Shallow fetch depth. `0` fetches full history. |
| `fetchFilter` | string | — | Partial-clone filter passed to git, for example `blob:none`. |
| `fetchTags` | boolean | TBD | Fetches tags. |
| `persistCredentials` | boolean | `false` | Keeps the job token in `.git/config` so later steps can run git commands. The token expires with the job. |
| `submodules` | TBD | TBD | Fetches submodules through the server proxy. Works only for submodules on a configured service connection. |
| `path` | string | see below | Checkout folder, relative to `Pipeline.Workspace`. |
| `sparseCheckoutDirectories` | string | — | Directories for a sparse checkout. Format TBD. |
| `sparseCheckoutPatterns` | string | — | Patterns for a sparse checkout. Format TBD. |
| `workspaceRepo` | boolean | TBD | Makes this checkout the job's default working directory (`System.DefaultWorkingDirectory`). TBD: confirm. |
| `lfs` | — | — | Rejected. |

Path rules: a job with one checkout puts it in `s/` (`Build.SourcesDirectory`). A job with
several checkouts puts each in `s/<repoName>`. `path` overrides both. Checkouts are counted by
distinct repositories, so two checkouts of `self` still put it in `s/`.

Agents fetch through the server's git proxy with a short-lived job token, and only the commit
SHA pinned for the run (see [agents.md](agents.md)).

A regular job on an agent pool with no `checkout` step checks out `self` first. The Plan writes
that step out. Deployment jobs and `pool: server` jobs have an implicit `checkout: none`.
`checkout: none` in a regular job turns the implicit checkout off.

### Common step properties

Every step accepts these keys.

| Key | Type | Default | Notes |
|---|---|---|---|
| `displayName` | string | generated | Label in the log and timeline. See [Generated step names](#generated-step-names). |
| `name` | string | — | Step identifier. Needed to read the step's output variables as `$(name.var)` or `outputs['name.var']`. Letters, digits and `_`, not starting with a digit; unique in the job (in each hook of a deployment). |
| `condition` | expression | `succeeded()` | See [expressions.md](expressions.md#default-condition-rules). |
| `continueOnError` | boolean | `false` | A failure gives `SucceededWithIssues` and the job goes on. |
| `enabled` | boolean | `true` | `false` skips the step. |
| `env` | mapping | — | Extra environment variables. The only way to pass a secret to a process. |
| `timeoutInMinutes` | number | `0` | `0` means no step-level limit (the job timeout still applies). |
| `retryCountOnTaskFailure` | number | `0` | Retries after a failure. Maximum TBD. |
| `target` (**post-v1**) | `host` \| container alias | the job container in a container job, else `host` | Where the step runs. |

```yaml
- bash: ./integration-tests.sh
  name: itest
  displayName: Integration tests
  condition: and(succeeded(), ne(variables['Build.Reason'], 'PullRequest'))
  continueOnError: true
  timeoutInMinutes: 15
  retryCountOnTaskFailure: 2
  target: host
  env:
    API_TOKEN: $(ApiToken)
```

### Generated step names

A step with no `displayName` gets one in the Plan:

| Step | Generated `displayName` |
|---|---|
| `script`, `bash`, `pwsh`, `powershell` | The first line of the script, cut at 60 characters with `...` added |
| `publish` | `Publish <artifact>` |
| `download` | `Download <artifact>`, or `Download all artifacts` without `artifact` |
| `checkout` | `Checkout <repository>`, for example `Checkout self` |
| `task` | The task reference as written, for example `FileCopy@1` |

### Script properties

`script`, `bash`, `pwsh` and `powershell` also accept these keys. They map to the task inputs of
the same name.

| Key | Type | Default | Applies to | Notes |
|---|---|---|---|---|
| `workingDirectory` | string | per task (`CommandLine@1`: `$(Build.SourcesDirectory)`) | all four | Folder the script runs in. |
| `failOnStderr` | boolean | `false` | all four | Any stderr output fails the step. |
| `errorActionPreference` | string | `stop` | `pwsh`, `powershell` | Prepended as `$ErrorActionPreference`. Allowed values: see [tasks/PowerShellScript.md](tasks/PowerShellScript.md). |
| `ignoreLASTEXITCODE` | boolean | `false` | `pwsh`, `powershell` | Skips the final `$LASTEXITCODE` check. |

```yaml
- pwsh: ./tools/stage.ps1 -Out $(Build.ArtifactStagingDirectory)
  workingDirectory: $(Build.SourcesDirectory)/deploy
  errorActionPreference: stop
  failOnStderr: false
```

## templates

Templates are YAML files that the compiler expands into the pipeline before it runs. They keep
app repositories thin: the shared logic lives in a central template repository.

### Kinds

| Kind | Referenced from | Template file body |
|---|---|---|
| Stage template | an item of `stages:` | `parameters` + `stages` |
| Job template | an item of `jobs:` | `parameters` + `jobs` |
| Step template | an item of `steps:` | `parameters` + `steps` |
| Variable template | an item of list-form `variables:` | `parameters` + `variables` |
| Extends template | root `extends:` | `parameters`, `variables`, `pool`, `lockBehavior`, and one of `stages` / `jobs` / `steps`. Any other key is an error. |

Stage template call:

```yaml
stages:
  - template: stages/build-dotnet.yml@templates
    parameters:
      appName: MyApp
      projectPath: src/MyApp/MyApp.csproj
```

Job template:

```yaml
# jobs/lint.yml
parameters:
  - name: pool
    type: string
    default: linux-docker-builds

jobs:
  - job: Lint
    pool: ${{ parameters.pool }}
    steps:
      - script: make lint
```

```yaml
jobs:
  - template: jobs/lint.yml@templates
  - job: Test
    steps:
      - script: make test
```

Step template:

```yaml
steps:
  - checkout: self
  - template: steps/iis-deploy-task.yml@templates
    parameters:
      appName: MyApp
      packagePath: $(Pipeline.Workspace)/drop/MyApp.zip
```

Extends:

```yaml
extends:
  template: pipelines/dotnet-iis.yml@templates
  parameters:
    appName: MyApp
    projectPath: src/MyApp/MyApp.csproj
    environments:
      - name: staging
        tags: iis
      - name: production
        tags: iis,web
```

`extends` keys:

| Key | Type | Default | Notes |
|---|---|---|---|
| `template` | string | required | `path` or `path@alias`. |
| `parameters` | mapping | — | Checked against the template's `parameters`. |

A file with `extends` may hold only `name`, `trigger`, `pr`, `schedules`, `resources`,
`parameters` and `appendCommitMessageToRunName` next to it; any other key is an error that says
to move it into the template. `extends` is one level deep: an extends template cannot extend
another template.

An environment's `required_template` check can demand that a run extends a specific template at
a specific ref (see [environments-and-approvals.md](environments-and-approvals.md)).

### Paths and repositories

| Reference | Resolves to |
|---|---|
| `stages/build.yml` | Relative to the file that contains the reference, in the same repository. |
| `../variables/common.yml` | Same rule; `..` moves up from the including file's folder. |
| `/stages/build.yml` | From the root of the repository that holds the including file. |
| `stages/build.yml@templates` | From the root of repository resource `templates`, at its pinned SHA. |
| `steps/app.yml@self` | From the root of the repository that holds the root pipeline file. |

A relative path inside a template that came from `@templates` stays in `templates`. Use `@self`
to reach back into the app repository.

### Template expressions

Inside templates (and pipeline files) `${{ }}` directives shape the YAML at compile time.

`if` / `elseif` / `else`:

```yaml
strategy:
  ${{ if eq(parameters.strategy, 'runOnce') }}:
    runOnce:
      deploy:
        steps:
          - bash: ./deploy.sh
  ${{ elseif eq(parameters.strategy, 'rolling') }}:
    rolling:
      maxParallel: ${{ parameters.maxParallel }}
      deploy:
        steps:
          - bash: ./deploy.sh
  ${{ else }}:
    runOnce:
      deploy:
        steps:
          - bash: echo "unknown strategy"; exit 1
```

Conditional list item:

```yaml
steps:
  - ${{ if ne(parameters.healthCheckUrl, '') }}:
    - task: HttpRequest@1
      inputs:
        method: GET
        url: ${{ parameters.healthCheckUrl }}
```

`each` over a list:

```yaml
stages:
  - ${{ each env in parameters.environments }}:
    - template: stages/deploy-iis.yml
      parameters:
        environment: ${{ env.name }}
        tags: ${{ env.tags }}
```

`each` over a mapping (`pair.key`, `pair.value`):

```yaml
variables:
  ${{ each pair in parameters.settings }}:
    ${{ pair.key }}: ${{ pair.value }}
```

`insert` merges a mapping into the mapping that contains it:

```yaml
env:
  FIXED: '1'
  ${{ insert }}: ${{ parameters.extraEnv }}
```

Functions and value rules for these directives are in [expressions.md](expressions.md).

### Limits

| Limit | Value |
|---|---|
| Template files per run | 100 distinct files |
| Nesting depth | 100 levels of template inclusion |
| YAML size | 20 MB across all files of a run |
| YAML anchor/alias expansion | 10,000 nodes produced by aliases per run |
| Expression length | 10,000 characters |
| Expanded tree | 100,000 nodes after expansion |
| Expanded text | 20 MB of scalar text across the expanded tree |
| Expansion steps | 1,000,000 `each` iterations and `${{ }}` evaluations |

Exceeding a limit is a compile error, and the compile stops there. The expanded text is counted
as aliases, substitutions and expression results are produced. Functions spend a second 20 MB
budget on all the text they read and build in one compile, intermediate strings included. A
function such as `replace` or `format` that would build a string over what is left fails before
it builds it.

### YAML surface

- One document per file. A second `---` document is an error.
- Anchors and aliases are allowed, under the alias cap above.
- Merge keys (`<<`) and explicit tags (`!!str`, `!custom`) are rejected.
- Keys are text. A duplicate key in one mapping is an error.
- A UTF-8 byte order mark is removed. A file that is not UTF-8 is an error.
- A tab in indentation is reported with a hint to use spaces.

### Expansion order

1. **Fetch** `pipeline.yml` at the pushed commit.
2. **Parse** it and enforce the limits.
3. **Pin** every `resources.repositories[].ref` to a commit SHA.
4. **Expand** `template:` references and `extends`, recursively. Each call is checked against
   the template's typed `parameters`. Then `${{ if / elseif / else / each / insert }}` and plain
   `${{ }}` are evaluated.
5. **Normalize** shorthands to tasks, resolve `Name@Major` to a pinned version, merge variables
   per scope, and check matrix shapes.
6. **Validate**: unique names, `dependsOn` targets exist and have no cycles, hooks are valid for
   the strategy, every `pool` resolves, no unsupported keys.
7. **Output** the run plan, plus the list of templates used (`alias`, `path`, `sha`) for the
   `required_template` check.

## Unsupported keys

The compiler rejects these with a precise error at `file:line:col`. Nothing is silently ignored:
`uses` on a job is parsed and ignored with one warning.

| Construct | Why |
|---|---|
| `pool.vmImage` | There are no hosted agents. Use a pool `name`. |
| `strategy.canary` on a deployment | Only `runOnce` and `rolling` exist. |
| `environment.resourceType: Kubernetes` | Only `virtualMachine` resources exist. |
| `resources.builds`, `resources.packages`, `resources.webhooks` | Not supported. |
| `checkout.lfs` | Git LFS is not shipped. |
| `container`, `services`, `resources.containers`, step `target` | Post-v1: "not supported yet". Windows container jobs come after the Linux ones; how the compiler detects a Windows target is TBD. |
| Unknown keys | Rejected with a did-you-mean suggestion. |
| Unknown tasks or versions | Rejected with a did-you-mean suggestion. |

Example diagnostics. Each has a severity (`error` or `warning`), a position and a message. An
error inside a template names the line that included it.

```text
pipeline.yml:14:7: unknown key 'dependOn' in job 'Release'; did you mean 'dependsOn'?
pipeline.yml:22:9: unknown task 'CopyFile@1'; did you mean 'FileCopy@1'?
pipeline.yml:5:3: 'pool.vmImage' is not supported: there are no hosted agents; use 'pool.name'
pipeline.yml:9:5: warning: 'uses' is ignored
steps/bad.yml:3:5: unknown key 'workingDir' in a 'script' step (included from pipeline.yml:3)
```

A compile reports at most 100 diagnostics. Each distinct diagnostic is reported once, even when
the template that holds it is included several times. The compiler's own test fixtures, in
`internal/server/compiler/testdata/negative/`, pin the exact text of each error case.

See also: [examples/dotnet-iis-app/pipeline.yml](../examples/dotnet-iis-app/pipeline.yml),
[examples/docker-api-app/pipeline.yml](../examples/docker-api-app/pipeline.yml),
[examples/library-ci/pipeline.yml](../examples/library-ci/pipeline.yml),
[examples/nightly-db-maintenance/pipeline.yml](../examples/nightly-db-maintenance/pipeline.yml),
[examples/templates-repo/](../examples/templates-repo/).
