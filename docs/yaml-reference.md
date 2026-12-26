# Pipeline YAML reference

> Status: implemented in v1. Container jobs (`resources.containers`, `container`, `services`, step `target`) are implemented after v1 (2026-10-29), in ADR 0030.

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
| `steps:` | One implicit stage with one implicit job. This shape also accepts `condition`, `continueOnError`, `timeoutInMinutes`, `cancelTimeoutInMinutes`, `strategy`, `workspace`, `templateContext`, `container` and `services` (see [jobs](#jobs)); `displayName` and `dependsOn` are rejected. |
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
expand. A `${{ }}` inside `name`, `trigger`, `pr`, `schedules`, `resources.pipelines`, or the `name`,
`endpoint` and `trigger` of a repository resource with a `trigger`, is a diagnostic.

| Key | Type | Default | Notes |
|---|---|---|---|
| `name` | string | `$(Date:yyyyMMdd)$(Rev:.r)` | Run-number format. See [Run name format](#run-name-format). |
| `appendCommitMessageToRunName` | boolean | `true` | Appends the first line of the commit message to the run's display name. |
| `trigger` | `none` \| list \| mapping | every branch | Push trigger. See [trigger](#trigger). |
| `pr` | `none` \| list \| mapping | every target branch | Pull-request trigger. See [pr](#pr). |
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
| `$(Date:yyyyMMdd)` | The time the run is compiled, in UTC, in the given format. The letters are `yyyy`, `MM`, `dd`, `HH`, `mm` and `ss`; nothing else may appear inside the token. | `20261020` |
| `$(Rev:r)` | A revision counter of the pipeline. It starts at 1 and increases by one for each run whose name, with every other token expanded and this token removed, is the same. Characters around `r` inside the token are kept: `$(Rev:.r)` gives `.3`. Several `r` pad with zeros: `$(Rev:rrr)` gives `003`. | `3` |
| `$(Build.*)` | A predefined `Build` variable known at compile time, for example `$(Build.SourceBranchName)`, matched in any letter case ([variables.md](variables.md#build)). | `main` |

```yaml
name: $(Build.SourceBranchName)-$(Date:yyyyMMdd)$(Rev:.r)   # main-20261020.3
```

Rules:

- Without `name`, the format is `$(Date:yyyyMMdd)$(Rev:.r)`. So the counter restarts each day.
- A name has at most one `$(Rev)` token.
- The format, and the build number it expands to, are at most 1,024 bytes each. A longer one is a diagnostic.
- Only the tokens above are allowed. `$(Build.BuildId)` is the run's id, written in when the run is stored. A user variable, another run-time value, an unknown token or an unclosed `$(` is a diagnostic. A manual queue then answers `422`; a triggered run is created failed.
- The characters `"` `/` `:` `<` `>` `\` `|` `?` `*` `@`, and a trailing `.`, become `_` in the build number.
- The run's display name is the build number, then a space and the first line of the commit message unless `appendCommitMessageToRunName` is `false`. Control characters are removed, and it is cut at 255 characters.
- A run whose pipeline could not be compiled gets the default format.

A step cannot change the number yet: the agent ignores `build.updatebuildnumber` with a warning
(see [logging-commands.md](logging-commands.md#buildupdatebuildnumber)).

### lockBehavior

`lockBehavior` only matters when a stage uses an environment that has an `exclusive_lock` check
(checks are configured on the environment, never in YAML; see
[environments-and-approvals.md](environments-and-approvals.md)).

| Value | When another run holds the lock |
|---|---|
| `sequential` | The stage waits until the lock is released; waiting stages take it oldest run first. |
| `runLatest` | Older runs of the same pipeline that are waiting for the lock are canceled; the newest run goes next. |

The root value is the default; a stage can override it with its own `lockBehavior`.

## trigger

Push (CI) trigger for the repository that holds the pipeline file. A matching push starts a run
with `Build.Reason` = `IndividualCI` (or `BatchedCI` when batching applies).

A disabled pipeline ignores every trigger: `trigger`, `pr`, `schedules`, and the `trigger` of a
repository or pipeline resource. Resuming it does not replay what it missed; a schedule fires at its
next time ([api/rest.md](api/rest.md#post-apiprojectsppipelinesiddisable)).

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
| `batch` | boolean | `false` | When `true`, a push to a branch that has an unfinished `IndividualCI` or `BatchedCI` run of this pipeline starts no run at once. See [Batching](#batching). |
| `branches.include` | list | `*` when only `exclude` is set | Branch name patterns. Wildcards allowed. |
| `branches.exclude` | list | — | Branch name patterns to skip. |
| `paths.include` | list | all paths | Start a run only when the push changes at least one matching path. Paths are relative to the repository root. |
| `paths.exclude` | list | — | Do not start a run when every changed path matches. |
| `tags.include` | list | — | Git tag patterns whose push starts a run. |
| `tags.exclude` | list | — | Git tag patterns to skip. |

Matching rules:

- In a pattern, `*` matches any run of characters, `/` included, and `?` matches one character. `release/*` matches `release/2026/q4`.
- Branch and tag names match short (`main`, `v1.0`) or full (`refs/heads/main`, `refs/tags/v1.0`), in patterns and in pushes alike.
- An exclude pattern wins over an include pattern.
- A tag push starts a run only when `tags.include` matches it and `tags.exclude` does not. Without `tags.include`, tags start nothing, also when the `trigger` key is absent.
- A path filter matches when at least one changed path is included and not every changed path is excluded. A push's changed paths are those between its old and new commit. For a new branch, or a force push whose new commit does not descend from the old one, they are those since the merge base with the default branch; with no merge base, or when the default branch already holds the new commit (a push of the default branch itself, or a tag on it), every path matches ([git-hosts.md](git-hosts.md#34-polling-compared-with-webhooks)).
- `trigger` and its filters are read from the pipeline file at the pushed commit. A deleted branch or tag starts no run, and neither does a commit without the pipeline file.
- A file that does not parse matches as if it had no `trigger` key. Its run, like the run of a file that does not compile, is created finished with result `Failed` and carries the diagnostics.
- A tag run builds `refs/tags/<name>` at the tag's commit; an annotated tag is peeled to its commit.

### Batching

With `batch: true`, a push to a branch that has an unfinished `IndividualCI` or `BatchedCI` run of
this pipeline starts no run at once. When that run finishes, one `BatchedCI` run of the branch's
newest recorded commit starts, unless that commit already has a run, another CI run of the branch
is still unfinished, or the pipeline file at that commit no longer has `batch: true` or no longer
matches the push. A run held only by a waiting [manual stage](#manual-stages) counts as finished
here, so it never holds back the next run of its branch.
Tags and pull requests are never batched.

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
| `pr` | `none` \| list \| mapping | every target branch | No `pr` key at all means a pull request to any target branch starts a run, like a missing `trigger` key. `none` disables pull request runs. A list is shorthand for `branches.include`. |
| `autoCancel` | boolean | `true` | A new push to the pull request, a close and a merge each cancel the pull request's unfinished runs whose own file had `autoCancel` on. See [Auto-cancel](#auto-cancel). |
| `drafts` | boolean | `true` | When `false`, draft pull requests do not start runs. |
| `branches.include` / `branches.exclude` | list | `*` when only `exclude` is set | Patterns matched against the pull request's **target** branch, with the [trigger](#trigger) matching rules. |
| `paths.include` / `paths.exclude` | list | all paths | Same rules as in [trigger](#trigger). |

What starts a run, when the target branch matches:

- a new pull request, a new head commit, a new target branch, or a reopened pull request;
- a draft marked ready for review, when `drafts` is `false`. With `drafts: true` its head was already built, so it starts none;
- never a pull request turned into a draft, a closed or merged one, or a draft when `drafts` is `false`.

A pull request run builds the pull request's **head commit**, never a merge result, and its
`pr` rules come from the pipeline file at that commit. Its `Build.SourceBranch` is
`refs/pull/<number>/head` on every host; `System.PullRequest.SourceBranch` holds the real source
branch ([variables.md](variables.md#system)). A commit without the pipeline file starts no run.

Webhooks and polling start the same pull request runs. Path filters always use the whole pull
request diff, from the merge base with the target branch to the head commit
([git-hosts.md](git-hosts.md#34-polling-compared-with-webhooks)). A pull request that matches
`branches` but is excluded by its path filters starts no run. When the connection reports status,
it gets a neutral-pass status instead ([git-hosts.md](git-hosts.md#52-when-statuses-are-posted)); a pull
request from a fork gets a run that waits for authorization instead, since its filters come from its own head.

A pull request from a fork builds and is flagged: `System.PullRequest.IsFork` = `True`, and the
run's `pullRequest.isFork` is `true`. Its run waits until a user with `runs.queue` authorizes it,
and then gets no secrets or connections, deploys nothing and never runs on an environment's agent
([security.md](security.md#pull-requests-from-forks)). On `ms-git-repos`, pull requests from forks
start no run (TD-31).

A pull request run never fires a [pipeline trigger](#pipeline-resources), so no other pipeline
builds on unmerged code.

### Auto-cancel

With `autoCancel` on, these cancel the unfinished runs of the same pull request number:

- a new pull request run, which cancels the earlier runs of its pipeline;
- a close or a merge of the pull request, which cancels its runs in every pipeline of the
  repository.

Only the older run's own `autoCancel` decides: the value in the file at the commit that run built.
A run whose file did not compile counts as `autoCancel: true`. The new run's value plays no part. A
canceled run ends `Canceled` by the rules of
[api/rest.md](api/rest.md#post-apirunsidcancel), and no audit row is written.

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
| `cron` | string | required | Five fields (minute, hour, day of month, month, day of week), always UTC. At most 256 bytes. See the rules below. |
| `displayName` | string | — | Label shown in the UI. At most 256 bytes. |
| `branches.include` / `branches.exclude` | list | the default branch | Branches the schedule runs on, with the [trigger](#trigger) matching rules. One run per matching branch. |
| `batch` | boolean | `false` | `true` skips a firing on a branch while this schedule's previous run on that branch is unfinished. |
| `always` | boolean | `false` | `false` skips a firing on a branch when the branch head is the commit of this schedule's last run on that branch. `true` runs every time. |

Cron rules:

- Each field is a comma list of `*`, a number `n`, or a range `n-m`. `*` and a range may be followed by a step, `/s`, with `s` at least 1: `*/15` is every 15 minutes.
- The ranges are minute 0–59, hour 0–23, day of month 1–31, month 1–12 and day of week 0–7, where both 0 and 7 are Sunday. Names such as `MON` or `JAN` are not accepted.
- When neither the day of month nor the day of week starts with `*`, a day matching either fires the schedule, as in Vixie cron: `0 0 1 * 1` fires on the 1st and on every Monday.
- An invalid cron is reported in the pipeline's `rulesError` ([api/rest.md](api/rest.md#get-apiprojectsppipelines)). That schedule never fires; the other schedules still do.
- A pipeline has at most 100 schedules. More, or a `cron` or `displayName` over 256 bytes, is an error: the pipeline keeps its previous rules and shows the error in `rulesError`, and a run of that file fails to compile.

How schedules fire:

- The schedule list comes from the pipeline file on the default branch, read when the pipeline is registered and on every push to the default branch ([git-hosts.md](git-hosts.md#rules-from-the-default-branch)). Schedules in other branches' copies of the file are ignored.
- The leader replica checks each minute of the database clock. A minute that passed while no leader ran is not replayed, and a new leader never fires a minute twice.
- Each firing runs on every branch its filter selects, at that branch's head. A branch whose head has no pipeline file gets no run.
- A schedule is identified by its cron, its branch filter, its `displayName` and its position in the list. Changing any of them starts its `always` and `batch` history afresh.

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
| `type` | `git` \| `github` \| `gitlab` \| `library` | `git` | With `type: git`, the kind of the service connection in `endpoint` decides the git host. `library` reads a template library that applies to the pipeline's project ([templates.md](templates.md)): `name` is the library, global and without regard to case, `ref` is `main` or `latest` (the newest version), a tag (`refs/tags/<tag>` or its bare name) or a version id, and `endpoint`, `trigger` and `checkout` of its alias are diagnostics. |
| `name` | string | required | Repository path under the connection URL, for example `platform/pipeline-templates`; `project/repo` on `ms-git-repos` ([git-hosts.md](git-hosts.md#1-capabilities-by-connection-kind)). |
| `ref` | string | `refs/heads/main` | Branch, tag or 40-character commit SHA, in lowercase hex. A short name is a branch. `${{ }}` is allowed here. |
| `endpoint` | string | the pipeline's own connection | Name of the git connection, in the pipeline's project, that gives access to the repository. A missing connection, or one that is not a git kind, is a diagnostic. With `type: github` or `type: gitlab`, the connection must be of that kind. |
| `trigger` | `none` \| list \| mapping | — | Pushes to this repository start a run of this pipeline, with `Build.Reason` = `ResourceTrigger`. Same shape and matching rules as root [trigger](#trigger). See [Repository triggers](#repository-triggers). |

Pinning: at compile time the server resolves every `ref` to a commit SHA on its mirror and
stores it on the run. A branch or tag is read after fetching every branch and tag; a tag pins
the tag's commit; a SHA the mirror lacks is fetched. Every checkout and template read in that run
uses the pinned SHA, and a rerun reuses it (see
[artifacts-and-redeploy.md](artifacts-and-redeploy.md)). A ref that does not resolve fails the
compile. A run of a pull request from a fork cannot pin repository resources: a repository
resource that its pipeline has fails the compile.

#### Repository triggers

- The repository triggers come from the pipeline file on the default branch, not from the
  pushed commit ([git-hosts.md](git-hosts.md#rules-from-the-default-branch)). `name`, `endpoint`
  and `trigger` must be literals there. A trigger whose connection is missing or not a git kind
  is reported in the pipeline's `rulesError` and ignored.
- A matching push starts a `ResourceTrigger` run. The pipeline's own repository is pinned to its
  default-branch head. The resource is pinned to the pushed commit, and its recorded ref becomes
  the pushed ref. Two aliases on the changed repository give one run, with both pinned.
- Path filters compare the push's old and new commit. A new branch or a force push of the
  resource repository matches every path (TD-45).
- Pull requests on the resource repository start nothing, and neither does a deleted branch or
  tag.
- A trigger on the pipeline's own repository is ignored with a warning in `rulesError`; `trigger`
  and `pr` govern that repository.
- When the resource's connection polls, the repository joins the poll set
  ([git-hosts.md](git-hosts.md#31-what-is-polled)).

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

Repository resources expose no variables yet. The design names them
`resources.repositories.<alias>.name`, `.ref`, `.type`, `.id`, `.url` and `.version`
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
| `pipeline` | string | required | Alias. Used by `download: <alias>`. |
| `source` | string | required | Name of the source pipeline, matched in any letter case. A source that does not exist is a diagnostic. |
| `project` | string | current project | Project of the source pipeline. Another project resolves only in a run that a user queues by hand, when that user may see every pipeline and every run of that project. In any other run the resource pins no run, with a compile warning. Its artifacts cannot be downloaded in either case (TD-57). |
| `version` | string | — | The build number (`Build.BuildNumber`) of the source run to consume, for example `20261020.1`. Since M9 the run pins the newest completed run of the source with that build number that is not a pull request run or a redeploy run, whatever its result. When none exists, the run fails to compile with an error naming the resource and the version. |
| `branch` | string | the source's default branch | Branch used to pick the run when the run was not started by this resource's trigger and has no `version`: the newest `Succeeded` run of the source on it. Pull request runs and redeploy runs are never picked. |
| `tags` | list | — | Run tags the picked run must carry. Runs carry no tags yet, so a resource with `tags` pins no run, also with `version`, and a download from it fails with a message that run tags are not supported (TD-58). |
| `trigger` | `true` \| `false` \| mapping | — | `true` starts this pipeline whenever a source run succeeds. No `trigger` means no automatic runs. |
| `trigger.enabled` | boolean | `true` | Turns the trigger on or off without deleting it. |
| `trigger.branches.include` / `.exclude` | list | every branch | Branch filter on the source run's branch, with the [trigger](#trigger) matching rules. |
| `trigger.stages` | list | — | Stages of the source run that must succeed. The trigger fires when the source run finishes and every listed stage ended `Succeeded` or `SucceededWithIssues`, whatever the run's own result. Stage names compare without case. |
| `trigger.tags` | list | — | Tags the source run must carry. Until runs carry tags, a trigger with `tags` never fires. |

Pipeline triggers:

- They come from the pipeline file on the default branch
  ([git-hosts.md](git-hosts.md#rules-from-the-default-branch)). `resources.pipelines` must be
  literal there.
- When a run of the source pipeline finishes with result `Succeeded` on a branch the filter
  matches, this pipeline gets one `ResourceTrigger` run, pinned to that source run. Other results
  start nothing. With `stages`, the listed stages decide instead of the run's result.
- The `stages` filter is checked when the source run finishes, not when the listed stages do, so
  a later stage, a waiting manual one too, holds the new run back (TD-51).
- A pull request run never fires a pipeline trigger, whatever its result.
- When both pipelines build the same repository, the new run builds the source run's branch and
  commit. Otherwise it builds this pipeline's default-branch head.
- A source pipeline in another project never triggers this pipeline. A run queued by hand can still
  pin its run (see `project` above), but its artifacts cannot be downloaded: since M9 a run reads
  only artifacts of its own project, until a grant exists (TD-57).

Pipeline resources expose no variables yet. The design names them
`resources.pipeline.<alias>.runID`, `.runName`, `.pipelineName`, `.sourceBranch`, `.sourceCommit`
and more (full list TBD; see [variables.md](variables.md#resources)). Artifacts of the resource run download to
`$(Pipeline.Workspace)/<alias>/<artifact>`.

### Container resources

> Status: implemented after v1 (2026-10-29), in ADR 0030. It was deferred from v1 on 2026-10-21.

`resources.containers[]` declares container images for container jobs (`container`), service
containers (`services`) and step targets (`target`). Container jobs run on Linux agents with
Docker; Windows container jobs are open item O6. What the agent does with them is in
[agents.md](agents.md#container-jobs).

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
        tasks: true
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `container` | string | required | Alias used by job `container`, job `services` and step `target`: letters, digits, `_`, `.` and `-`, starting with a letter or digit. Unique. |
| `image` | string | required | Image reference. The agent pulls it at the start of each job that uses it. |
| `endpoint` | string | — | A `registry` service connection, checked at compile time like a task's `connection:registry` input unless it holds a `$(var)` macro. The agent writes its login into the job's own docker config before the pulls; no `docker login` runs. A run from a fork receives no connections, so pulling an image that needs a login fails there. |
| `env` | mapping | — | Environment variables of the container. `$(var)` macros are expanded by the agent, secrets included; the values reach `docker` through its environment, never its arguments. |
| `ports` | list | — | Port mappings in `docker` CLI form, passed as `-p`. |
| `volumes` | list | — | Volume mappings in `docker` CLI form (`host:container`), passed as `-v`. |
| `options` | string | — | Extra flags for `docker create` (or `docker run` for a service), split into words like a task's `arguments`. Nothing is refused: the pipeline author owns the agent ([security.md](security.md)). |
| `mapDockerSocket` | boolean | `false` | `true` mounts the host's `/var/run/docker.sock` into the container, which gives it root on the host. |
| `mountReadOnly.work` | boolean | `false` | The work folder, mounted at its own path. |
| `mountReadOnly.tools` | boolean | `true` | The tools folder (`Agent.ToolsDirectory`), mounted at its own path. |
| `mountReadOnly.tasks` | boolean | `true` | The plugin task bundles (`_work/_tasks`), mounted at its own path. |
| `mountReadOnly.externals` | boolean | `true` | Accepted and has no effect: the agent has no externals folder. |

The agent mounts its folders at the same absolute paths inside a container as on the host, so
`Pipeline.Workspace`, `Build.SourcesDirectory`, `Agent.TempDirectory` and the other folder
variables mean the same path in a container step and in a host step (ADR 0030).

`${{ }}` is allowed inside `resources.containers`: it is expanded with the root's parameters and
variables, like a repository resource's `ref`.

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
| `name` | string | required with `value` | Variable name. Names that start with `secret`, or with a predefined prefix (`Build.`, `System.`, `Agent.`, `Environment.`, `Strategy.`, `Pipeline.`, `Resources.`; `System.Debug` excepted), are rejected (see [variables.md](variables.md#secret-variables)). |
| `value` | string | `''` (empty) | May use `${{ }}` (compile time) or be a whole `$[ ]` (runtime). |
| `readonly` | boolean | `false` | The variable cannot be overwritten later, for example by `task.setvariable`. |
| `group` | string | — | Pulls in every variable of a variable group of the pipeline's project, at this position in the list. Values load at runtime, not for `${{ }}`; a missing group fails run creation ([variables.md](variables.md#variable-groups)). |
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

Precedence, highest first: **matrix leg > job > stage > root > queue-time > pipeline settings**. A
variable set in YAML therefore wins over a queue-time value of the same name, and the predefined
variables win over all of them. A queue-time value counts only for a name the pipeline declares
([variables.md](variables.md#queue-time-and-pipeline-settings-variables)). Secret handling, output
variables, environment-variable mapping and groups are in [variables.md](variables.md).

## pool

`pool` picks where a job runs. It is allowed at the root, on a stage and on a job. A deployment
hook has no `pool`: every hook of a target runs on that target's agent, so a hook-level `pool` is a
compile error. A job without `pool` uses its stage's `pool`, then the root `pool`. If no level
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
| `name` | string | required in mapping form | Pool name, in any letter case: the run uses the spelling the pool is stored with, so `pool: Linux` runs on the pool `linux`. An administrator can limit a pool to projects; a job of another project fails when it starts. `$(var)` macros are expanded, for example matrix variables. |
| `demands` | list | — | Each entry is `cap` (the agent has capability `cap`) or `cap -equals value` (the capability equals that value, ignoring case). |
| `vmImage` | — | — | Rejected. There are no hosted agents. |

Demands are matched against each agent's capabilities: the detected ones, values given with
`minzo-client configure --capability key=value`, and user capabilities set by an admin (see
[agents.md](agents.md#concepts), which lists the detected capabilities). Names, the `-equals`
operator and values ignore case. A demand in any other form never matches.
Some tasks add demands on their own, as their pages list under "Automatic demands": for example
`bash` for `BashScript@1`, `docker` for `Docker@1` and `ComposeServices@1`, `npm` for `NpmCli@1`,
`maven` for `MavenBuild@1`, and `Agent.OS -equals Windows` for the IIS tasks. Since M12 the server
adds them to every dispatch of the job that any agent of the pool may claim. A dispatch pinned to one
deployment target or hook agent gets none, so a wrong target fails at the step instead of
waiting. The server does not add a tool that an earlier installer step of the same job puts on the
agent, such as `npm` after `InstallNode@1`. A job, not a deployment, with a job `container` gets
only `docker`, because the image brings the tools. The Plan does not show these demands. A demand
that depends on an input value, such as `pwsh`, is not added (TD-74).

`pool: server` jobs run server tasks only: `ManualApproval@1`, `ManualPause@1`, `Wait@1` and `HttpRequest@1`
(see [tasks/README.md](tasks/README.md)). Since M7 the server runs `Wait@1`, since M10
`ManualApproval@1`, since M12 `HttpRequest@1`, and after v1 `ManualPause@1`. See [Server jobs](#server-jobs).

```yaml
jobs:
  - job: Approve
    pool: server
    timeoutInMinutes: 120
    steps:
      - task: ManualApproval@1
        inputs:
          notifyUsers: dba-team
          approvers: dba.lim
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
| `trigger` | `manual` \| `automatic` | `automatic` | `manual`: the stage waits until a user starts it. See [Manual stages](#manual-stages). |
| `isSkippable` | boolean | `false` | Whether a user may skip the stage. UI behaviour TBD. |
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

Stage from a template:

```yaml
stages:
  - template: stages/deploy-docker.yml@templates
    parameters:
      environment: staging
      tags: docker
      strategy: runOnce
```

### Manual stages

A `trigger: manual` stage starts only when a user with `runs.queue` starts it
([api/rest.md](api/rest.md#post-apirunsidstagesnamestart)).

- When its dependencies are final, its condition is evaluated. A false condition skips it without
  waiting. A true one makes it wait, with status `waiting`.
- A user starts a waiting stage. Its jobs then start like those of any stage.
- While a waiting manual stage, and the stages after it, are all that is left, the run stays
  `running` with `waitingReason: manual`, and its git status is pending. The run holds no agent. For
  batched CI and batched schedules it counts as finished, so it never holds back the next run of
  its branch. It ends only when a user starts the stage or cancels the run
  (TD-50).
- A run cancel skips a manual stage that has not started, whatever its condition: nobody can start
  it any more.

Keep a manual stage out of pull request runs with a condition, so they do not wait:

```yaml
  - stage: Cleanup
    trigger: manual
    condition: and(succeeded(), ne(variables['Build.Reason'], 'PullRequest'))
    jobs:
      - job: Purge
        steps:
          - script: ./purge.sh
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
    workspace:
      clean: outputs
    variables:
      dotnetConfiguration: Release
    steps:
      - checkout: self
        fetchDepth: 0
      - script: dotnet test -c $(dotnetConfiguration)
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `job` | string | required | Job name, unique in the stage (compared without case). Letters, digits and `_`, not starting with a digit. |
| `displayName` | string | `job` | Label in the UI. |
| `dependsOn` | string \| list | none | Jobs in the same stage that must finish first. |
| `condition` | expression | `succeeded()` | See [expressions.md](expressions.md#default-condition-rules). |
| `continueOnError` | boolean | `false` | A failed job reports `SucceededWithIssues`, so dependents still see success. |
| `timeoutInMinutes` | number | `60` | At most 360 for a job on an agent, and at most 43200 (30 days) for a `pool: server` job; a larger value is a compile error. `0` means the maximum. A job on an agent counts from when an agent claims it, not while it waits in the queue. When it passes, the job is canceled and fails with `TimedOut`. |
| `cancelTimeoutInMinutes` | number | `5` | Time the job gets to stop after a cancel before it is force-failed with `TimedOut`. At most 60; a larger value is a compile error. `0` means 60. |
| `variables` | mapping \| list | — | Job-scope variables. |
| `pool` | string \| mapping | stage, then root `pool` | See [pool](#pool). |
| `strategy.matrix` | mapping | — | Named legs; each leg is a mapping of variables. One copy of the job per leg. |
| `strategy.maxParallel` | number | all legs | Most legs running at the same time. The Plan writes the leg count when it is not set. |
| `strategy.parallel` | number | — | Runs N identical copies (slots) of the job, at most 256. |
| `container` | string \| mapping | — | The job container: a `resources.containers` alias, an image reference (any other string, such as `ubuntu:24.04`), or a mapping with the keys of a [container resource](#container-resources) except `container`. Every step runs in it unless its `target` says otherwise. Since 2026-10-29. |
| `services` | mapping | — | `name: containerAlias`. Each service starts on the job's network with `name` as its host name, before the job container. A name uses letters, digits, `_` and `-`, and is not `job`. Since 2026-10-29. |
| `workspace.clean` | `outputs` \| `resources` \| `all` | — | What to delete before the job starts. See below. |
| `steps` | list | required | See [steps](#steps). |
| `templateContext` | mapping | — | Free-form data for `extends` templates. Details TBD. |
| `uses` | any | — | Parsed and ignored, with one warning (also at the root and on a deployment). |
| `template` | string | — | Job template reference instead of an inline job. |
| `parameters` | mapping | — | Parameters for `template`. |

`workspace.clean` values. The workspace is `_work/<pipelineId>/` with `s/` (sources), `a/`
(staging), `b/` (binaries) and `TestResults/`. Staging and `TestResults/` are recreated for every
job anyway. The agent deletes before the job's first step:

| Value | Deletes |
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

Each leg's variables are job variables for that copy, and they win over the job's own
`variables` of the same name. The compiler checks the matrix shape (each leg is a mapping of
scalar values). Leg names follow the job name rules: letters, digits and `_`, not starting with a
digit. Other jobs see the matrix job as one dependency: `dependencies.Test.result` is the worst
result of its legs, and one leg's outputs are read as
`dependencies.Test.outputs['linux_node24.<step>.<var>']`
([expressions.md](expressions.md#dependencies-and-stagedependencies)).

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
| server job | `job:` with `pool: server` | On the server: `ManualApproval@1`, `ManualPause@1`, `Wait@1`, `HttpRequest@1`. See [Server jobs](#server-jobs). |
| deployment | `deployment:` | See [Deployment jobs](#deployment-jobs). |

### Server jobs

A `pool: server` job runs in the server. It never reaches an agent and has no dispatch.

- Its steps run in order. A step's `condition` defaults to `succeeded()`, judged over the job's
  steps so far. A step condition sees `variables`, the job's merged variables, and the status
  functions, which take no names there. `dependencies` is not available. A condition that cannot
  be evaluated fails its step. `continueOnError` makes a failed step `SucceededWithIssues`.
- `$(name)` macros in a step's inputs expand in the server with the job's variables, so
  `delayForMinutes: $(soakMinutes)` works. A macro that names no variable stays as written.
- `timeoutInMinutes` defaults to 60, like any job. It is at most 43200 (30 days), and `0` means
  43200. It counts from when the job starts. When it passes, the job
  fails with `TimedOut` and the message `the job did not finish within its timeout`. Set it longer
  than the waits of its steps.
- A run cancel ends a running server job `Canceled` at once, unless its condition still holds
  under `canceled()`, as with `always()`.
- `Wait@1` runs since M7 ([tasks/Wait.md](tasks/Wait.md)), `ManualApproval@1` since M10
  ([tasks/ManualApproval.md](tasks/ManualApproval.md)), `HttpRequest@1` since M12
  ([tasks/HttpRequest.md](tasks/HttpRequest.md#in-pool-server)), and `ManualPause@1` after v1
  ([tasks/ManualPause.md](tasks/ManualPause.md)). In a server job,
  `HttpRequest@1` takes its base URL only from a generic connection: `url` is a compile error
  there. A task that does not run in `pool: server` is a compile error.
- A server job has no workspace. `checkout: none` is allowed; any other `checkout` step is a
  compile error.

### Container jobs

A job with `container`, `services`, or a step whose `target` names a container is a container
job (since 2026-10-29, ADR 0030).

```yaml
resources:
  containers:
    - container: sdk
      image: registry.internal/mirror/dotnet-sdk:8.0
      endpoint: internal-registry
    - container: pg
      image: registry.internal/mirror/postgres:16
      endpoint: internal-registry
      env:
        POSTGRES_PASSWORD: $(TestDbPassword)
jobs:
  - job: Test
    pool: linux-docker-builds
    container: sdk
    services:
      postgres: pg                      # reachable as host name postgres
    steps:
      - script: dotnet test             # runs in sdk
      - script: docker image ls
        target: host                    # runs on the agent
```

- The compiler adds the demand `containerJobs` to the job's pool. Only an agent that runs container
  jobs reports that capability: on Linux, with the docker CLI. A Windows or macOS agent, or an agent
  built before container jobs, never claims the job. The Plan shows the demand.
- `container`, `services` and any step `target`, even `target: host`, are compile errors in a
  `pool: server` job. `container`, `services` and a step `target` that names a container are
  compile errors in a deployment to VM or pool resources (TD-223).
- A service needs a container alias: `services: { db: }` is a compile error.
- The agent starts the containers in an `Initialize containers` step before the first step, and
  removes them when the job ends, also after a cancel or a timeout ([agents.md](agents.md#container-jobs)).
- Which tasks run in the container and which on the host: [agents.md](agents.md#container-jobs).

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
| `displayName`, `dependsOn`, `condition`, `continueOnError`, `timeoutInMinutes`, `cancelTimeoutInMinutes`, `variables`, `pool`, `container`, `services`, `workspace`, `templateContext`, `uses` | | | Same as in [jobs](#jobs). `pool: server` is a compile error: a deployment's hooks run on agents. A VM or pool deployment needs no `pool`, because its targets run on their own agents; it cannot use `container`, `services` or a step `target` that names a container (TD-223). |
| `steps` | — | — | Not allowed. Steps go in the strategy hooks. |
| `strategy.matrix`, `strategy.parallel` | — | — | Not allowed on a deployment. |

### environment

| Form | Example | Meaning |
|---|---|---|
| Name | `environment: staging` | The environment only. No resource targeting. |
| Name and resource | `environment: production.web-01` | One named resource in the environment, as a VM target (`resourceType: virtualMachine`). |
| Mapping | see table | Full control. |

| Key | Type | Default | Notes |
|---|---|---|---|
| `name` | string | required | Environment name, in any letter case: the run records the spelling the environment is stored with, so `environment: Staging` finds `staging`. `${{ }}` allowed. |
| `resourceName` | string | — | One resource by name. With `resourceType: pool`, one pool resource, which is named after its pool. |
| `resourceId` | number | — | One resource by id. With `resourceType: pool`, one pool resource. |
| `resourceType` | `virtualMachine` \| `pool` | `virtualMachine` when `resourceName`, `resourceId` or `tags` is set | `virtualMachine` targets the environment's VM resources (agents that joined the environment). `pool` targets the agents of the environment's pool resources. `Kubernetes` is rejected. |
| `tags` | string | — | Comma-separated rules; a target must match **all** of them: `iis` (has the tag), `'!iis'` (does not have it), `none` (has no tags), `'!none'` (has at least one). See [Tag rules](#tag-rules). Without `tags`, every resource is a target. Text only, not a YAML list. |
| `offlineTargets` | `fail` \| `skip` | `fail` | What an enabled target whose agent is offline does when the job starts. `fail` fails the job; `skip` leaves that target out and deploys to the rest. Only with a resource type, set or implied. |

Targeting:

- **No resource selector** (no `resourceType`, `resourceName`, `resourceId` or `tags`): one
  dispatch runs every lifecycle hook on one agent from the job's `pool`.
- **`resourceType: virtualMachine`**, or any of `resourceName`, `resourceId` and `tags`, which
  imply it: the targets are the environment's resources that match `tags`, ordered by name.
  Each target's hooks run on that target's own agent. If an enabled target agent is offline when
  the job starts, the job fails at once with `target offline: <name>`. Agents of a pool resource
  are never VM targets.
- **`resourceType: pool`**: the targets are the agents of the environment's pool resources. An
  admin adds a pool to the environment on its Resources tab
  ([environments-and-approvals.md](environments-and-approvals.md#pool-resources)).
  - `resourceName` or `resourceId` picks one pool resource. Without them, every pool resource of
    the environment counts.
  - An agent's tags are the ones it registered with (`minzo-client configure --tags`).
    `tags` keeps only the agents that match every rule. Without `tags`, every agent is a target.
  - Disabled agents are left out with a warning. Targets are ordered by agent name.
  - Each agent runs the hooks, and `$(Environment.ResourceName)` is the agent's name.
  - The name form `production.web-01` always means a VM resource.
- **`offlineTargets: skip`**: an enabled target whose agent is offline gets a `Skipped` row with
  the warning `target offline: <name>`, and the other targets deploy. A job that skipped a target
  ends `SucceededWithIssues` at best. When every target is offline, the job fails with
  `target offline: <names>`. The default, `fail`, fails the job as
  above. `offlineTargets` without a resource type is an error: `offlineTargets needs resources to
  target: set resourceType, resourceName, resourceId or tags`.

```yaml
environment: staging                       # no targets: one pool agent
```

```yaml
environment:
  name: production
  resourceType: virtualMachine
  tags: docker,orders
```

```yaml
environment:
  name: production
  resourceType: pool
  resourceName: linux-web                  # one pool resource; leave out for all of them
  tags: web                                # only the agents tagged web
  offlineTargets: skip                     # deploy to the online agents, skip the rest
```

#### Tag rules

| Rule | A target matches when it |
|---|---|
| `iis` | has the tag |
| `'!iis'` | does not have the tag, so also when it has no tags |
| `none` | has no tags |
| `'!none'` | has at least one tag |

- A comma means **and**: `'web,!iis'` selects targets that have `web` and do not have `iis`. There is
  no "or"; use two deployment jobs, or give the targets one shared tag.
- Letter case and spaces around commas are ignored.
- Put quotes around a value that starts with `!`. Without them YAML reads a type tag, which is an
  error.
- Leaving `tags` out, or `tags: ''`, selects **every** target. To keep a deployment away from tagged
  machines, write the rule (`'!iis'` or `none`).
- These do not compile: a `!` without one tag after it, a value with commas or spaces only, and a
  value with `$( )`, which is not expanded here. `${{ }}` works.
- A `'!tag'` that no target carries leaves nothing out. The job gets a warning that names it, because
  it is often a misspelling.
- `'!iis'` also selects a machine that joins later without the tag. Tag every machine and select by
  its tag when that must not happen.

```yaml
environment:
  name: production
  resourceType: virtualMachine
  tags: '!iis'                             # every machine except those tagged iis
```

### Strategies

| Key | Type | Default | Notes |
|---|---|---|---|
| `strategy.runOnce` | mapping of hooks | — | All targets at once (the same as `rolling` with `maxParallel: 100%`). |
| `strategy.rolling` | mapping of hooks | — | Targets in batches. |
| `strategy.rolling.maxParallel` | number \| `"x%"` | `1` | Batch size. A percentage is `ceil(targets × x / 100)`. The result is clamped to 1..number of targets. |

`canary` is rejected. `rolling` without a resource selector runs as one lifecycle dispatch on an
agent of the deployment's pool, and the compiler warns that it does. Rolling halts on the first
failed batch: `on.failure` runs on each failed target, later batches are marked `Skipped`, and the
job fails. After all batches succeed, `on.success` runs on every target. Full behaviour, including agent loss, is in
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

Each hook is a mapping with `steps` only. A hook-level `pool` is a compile error, because every
hook of a target runs on that target's agent.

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
| `steps` | list | required | Same step syntax as jobs. Step names are unique across all hooks of the deployment together. |

- Hooks 1–4 run in one dispatch per target, in order. A failed hook skips the rest of that
  target's hooks.
- Both strategies accept all six hooks, and none is required. The compiler rejects unknown hook
  names.
- `on.failure` and `on.success` always run as a dispatch of their own, pinned to the agent that
  ran the target's lifecycle dispatch, also in a deployment without resources. They run only when
  the job defines them, and none is created after a run cancel
  ([deployment-strategies.md](deployment-strategies.md#5-lifecycle-hooks)).

### Artifacts and checkout in deployments

- **Auto-download.** Since M9 the `deploy` hook starts with a visible step, "Download
  artifacts", that downloads every artifact of the run to `$(Pipeline.Workspace)/<artifact>`.
  A run without artifacts makes that step succeed with nothing downloaded. Add
  `- download: none` to the hook's steps to opt out. Artifacts of pipeline resources are not
  downloaded automatically; add `- download: <alias>`. A rerun of the stage downloads the same
  run's artifacts (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md)).
- **Implicit `checkout: none`.** Deployment hooks do not check out any repository unless a step
  asks for one, for example `- checkout: templates`.

```yaml
deploy:
  steps:
    - download: none                       # no auto-download
    - checkout: templates
      path: templates
    - bash: $(Pipeline.Workspace)/templates/scripts/linux/docker-deploy.sh
```

Deployment output variables use the key forms `<job>.<step>.<var>` (no resources) and
`<hook>_<resource>.<step>.<var>` (per target; for a pool target `<resource>` is the agent's name). See
[expressions.md](expressions.md#dependencies-and-stagedependencies).

## steps

Steps run in order inside a job. Every shorthand compiles to a task, so all steps share one
execution path.

| Shorthand | Compiles to | Notes |
|---|---|---|
| `script` | `CommandLine@1` | bash on Linux, cmd on Windows. |
| `bash` | `BashScript@1` | The job gets a `bash` demand, on every platform. |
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
| `artifact` | string | required | Artifact name. Publishing the same name twice in a run fails, also in another letter case. In a matrix or parallel job, or a deployment with several targets, put a value that differs per copy in the name, such as `drop-$(System.JobPositionInPhase)` or `logs-$(Environment.ResourceName)`; otherwise the second copy fails. Name rules: [tasks/ArtifactPublish.md](tasks/ArtifactPublish.md). |

### download

```yaml
- download: current
  artifact: drop
  patterns: '**/*.zip'
```

| Key | Type | Default | Notes |
|---|---|---|---|
| `download` | `current` \| pipeline alias \| `none` | required | `current`: this run. Alias: the run of a [pipeline resource](#pipeline-resources). `none`: opt out of the deployment auto-download. |
| `artifact` | string | all artifacts | Artifact to download. Without it, every artifact of the run is downloaded, and a run without artifacts fails the step. |
| `patterns` | string | `**` | File patterns inside the artifact, one per line; a line that starts with `!` excludes. A pattern that keeps no file gives a warning. |

`current` downloads to `$(Pipeline.Workspace)/<artifact>`; a pipeline alias downloads to
`$(Pipeline.Workspace)/<alias>/<artifact>`. Each artifact's folder is emptied before the download,
so no file of an earlier download stays. The archive's sha256 is checked before anything is
extracted. See [tasks/ArtifactDownload.md](tasks/ArtifactDownload.md).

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
| `inputs` | mapping | — | Task inputs. Names are as listed on each task page and matched case-insensitively. An input the page marks as required, or required under a condition the step's literal values meet, is a compile error when it is missing or empty and has no default ([tasks/README.md](tasks/README.md#calling-a-task)). See the task's page under [tasks/](tasks/README.md). |

Plugin tasks (built after v1, see [plugin-sdk.md](plugin-sdk.md)) use the same syntax. A name that no built-in task has resolves to the highest imported `Major.x.y` of the plugin task.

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
| `clean` | boolean | `false` | `true` runs `git reset --hard` and `git clean -ffdx` in an existing checkout, or empties the folder before the first one. |
| `fetchDepth` | number | `1` | Shallow fetch depth. `0` fetches the full history, and deepens a shallow checkout left by an earlier job. |
| `fetchFilter` | — | — | Rejected with any value, as a compile error at the key: the git proxy serves only the pinned commit, not a partial clone (ADR 0002). |
| `fetchTags` | boolean | `false` | Only `false` is accepted. The git proxy sends no tags (ADR 0002), so `fetchTags: true` is a compile error at the value. |
| `persistCredentials` | boolean | `false` | Keeps the job token in `.git/config` so later steps can run git commands. The token expires with the job. |
| `submodules` | `false` | `false` | Only `false` is accepted. The git proxy serves only the pinned commit of the checked-out repository, so `true`, `recursive` or any other value is a compile error at the value (TD-54). |
| `path` | string | see below | Checkout folder, relative to `Pipeline.Workspace`. |
| `sparseCheckoutDirectories` | string | — | Directories for a sparse checkout in cone mode, separated by white space, for example `src docs`. Needs git 2.35 on the agent. |
| `sparseCheckoutPatterns` | string | — | Patterns for a sparse checkout in non-cone mode, one per line. Wins over `sparseCheckoutDirectories` when both are set. Needs git 2.35 on the agent. A checkout without either turns an earlier sparse checkout off. |
| `workspaceRepo` | boolean | `false` | `true` makes this checkout's folder `System.DefaultWorkingDirectory` for the steps after it. |
| `lfs` | — | — | Rejected. |

Path rules: a job with one checkout puts it in `s/` (`Build.SourcesDirectory`). A job with
several checkouts puts each in `s/<alias>`, for example `s/self` and `s/templates`. `path`
overrides both. Checkouts are counted by distinct repositories, so two checkouts of `self` still
put it in `s/`.

The agent fails the checkout step when `path` is absolute or rooted, starts with a drive, leaves
the workspace with `..`, is `.`, names `a`, `b` or `TestResults` (in any case) or a folder inside
them, or equals, holds or sits inside the checkout folder of another repository in the job. It
does not expand `$(var)` macros in checkout options. Checkout needs git 2.31 or later on the
agent. The Windows agent brings its own git and uses it when none is on `PATH`.

Agents fetch through the server's git proxy with a short-lived job token, and only the commit
SHA pinned for the run (see [agents.md](agents.md)).

A regular job on an agent pool with no `checkout` step checks out `self` first. The Plan writes
that step out. Deployment jobs and `pool: server` jobs have an implicit `checkout: none`.
`checkout: none` in a regular job turns the implicit checkout off. In a `pool: server` job, any
`checkout` but `none` is a compile error, because the job has no workspace.

### Common step properties

Every step accepts these keys.

| Key | Type | Default | Notes |
|---|---|---|---|
| `displayName` | string | generated | Label in the log and timeline. See [Generated step names](#generated-step-names). |
| `name` | string | — | Step identifier. Needed to read the step's output variables as `$(name.var)` or `outputs['name.var']`. Letters, digits and `_`, not starting with a digit. Unique in the job, compared without case; in a deployment, unique across all its hooks together, so each output key names one step. A repeated name is a compile error at the second step. |
| `condition` | expression | `succeeded()` | See [expressions.md](expressions.md#default-condition-rules). |
| `continueOnError` | boolean | `false` | A failure gives `SucceededWithIssues` and the job goes on. |
| `enabled` | boolean | `true` | `false` skips the step. |
| `env` | mapping | — | Extra environment variables, with `$(var)` macros expanded. The only way to pass a secret to a process, and the only way to set a name the agent never maps from variables, such as `PATH` or `NODE_OPTIONS` ([variables.md](variables.md#environment-variable-mapping)). |
| `timeoutInMinutes` | number | `0` | `0` means no step-level limit (the job timeout still applies). A step past it is stopped and fails; the job goes on with the next step. |
| `retryCountOnTaskFailure` | number | `0` | Retries after a failure. Maximum `10`; a higher value is a compile error at the value. A step is never retried after its timeout, a cancel or a stop. Each attempt's log starts with `Attempt n of m`. |
| `target` | `host` \| container alias | the job container in a container job, else `host` | Where the step runs. Any other value is a compile error. An alias other than the job container's is started like the job container at the start of the job. Not a key of a `checkout` step, which always runs on the host. See [Container jobs](#container-jobs). |

```yaml
- bash: ./integration-tests.sh
  name: itest
  displayName: Integration tests
  condition: and(succeeded(), ne(variables['Build.Reason'], 'PullRequest'))
  continueOnError: true
  timeoutInMinutes: 15
  retryCountOnTaskFailure: 2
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
| Trigger rules | 1 MB of text across `trigger`, `pr`, `schedules` and `resources`, counting text an alias repeats each time |
| Run name | 1,024 bytes for the `name` format and for the build number |
| Plan size | 32 MB of text in a run's plan, counting what every job repeats, such as its pool. A larger run is created failed. |

Exceeding a limit is a compile error, and the compile stops there. The expanded text is counted
as aliases, substitutions and expression results are produced. Functions spend a second 20 MB
budget on all the text they read and build in one compile, intermediate strings included. A
function such as `replace` or `format` that would build a string over what is left fails before
it builds it. The `.*` filter spends one for each element it visits, a property read after it
spends one plus the property name's length for each element, and a key in `[ ]` that is computed
spends its length. An `each` over a computed value, such as `iif(...)`, spends one for each node
of the copy it loops over. A function that passes the budget stops the compile, as any limit does.

The same 20 MB budget applies when a job starts: all the `$[ ]` values of one job share it, for
what their functions read and build and for the text each value ends up with. A value that passes
it fails the job. When the server expands `$(name)` macros, for example in a pool name, a
connection input or a step of a `pool: server` job, a result that would pass 20 MB is left as
written, with no macro expanded.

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
`uses` on the root, a job or a deployment is parsed and ignored with one warning.

| Construct | Why |
|---|---|
| `pool.vmImage` | There are no hosted agents. Use a pool `name`. |
| `strategy.canary` on a deployment | Only `runOnce` and `rolling` exist. |
| `environment.resourceType: Kubernetes` | Only `virtualMachine` and `pool` resources exist. |
| `resources.builds`, `resources.packages`, `resources.webhooks` | Not supported. |
| `checkout.lfs` | Git LFS is not shipped. |
| `checkout.fetchFilter`, `fetchTags: true`, `submodules` other than `false` | The git proxy serves only the pinned commit: no partial clone, no tags, no submodules. |
| `retryCountOnTaskFailure` above `10` | The maximum is `10`. |
| `container`, `services` or any step `target` (`target: host` too) in a `pool: server` job; `container`, `services` or a step `target` naming a container in a deployment to VM or pool resources | Container jobs run on the agents of the job's pool, without `resourceType`. `target` on a `checkout` step is an unknown key. |
| Unknown keys | Rejected with a did-you-mean suggestion. |
| Unknown tasks or versions | Rejected with a did-you-mean suggestion. |
| A task without `@Major` | "task 'X' needs a major version". |
| `pool` on a deployment hook | All hooks of a target run on one agent. Set `pool` on the deployment. |
| Removed tasks | "X@n was removed; use Y@1", or for a task that logged in to another machine, such as `SshCommand@1`, "X@n was removed; run the steps in a deployment job on an agent installed on that machine". |
| Catalogue tasks that are not built yet | "task 'X@n' is tier Svc: task not implemented yet". [tasks/README.md](tasks/README.md#tiers) lists what is built. |

Example diagnostics. Each has a severity (`error` or `warning`), a position and a message. An
error inside a template names the line that included it.

```text
pipeline.yml:14:7: unknown key 'dependOn' in job 'Release'; did you mean 'dependsOn'?
pipeline.yml:22:9: unknown task 'CopyFile@1'; did you mean 'FileCopy@1'?
pipeline.yml:5:3: 'pool.vmImage' is not supported: there are no hosted agents; use 'pool.name'
pipeline.yml:9:5: warning: 'uses' is ignored
pipeline.yml:31:16: 'fetchTags: true' is not supported: the git proxy sends no tags; remove it or set it to false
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
