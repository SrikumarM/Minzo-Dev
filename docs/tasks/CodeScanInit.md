# CodeScanInit@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> Needs the platform's **code-scanning store**, which is backlog.

## Purpose

Creates a CodeQL database for the job's sources before the build runs. A later
`CodeScanAnalyze@1` step finishes the database, runs the queries and sends the results to the
code-scanning store.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | The CodeQL bundle in the agent's tool cache, or `enableAutomaticCodeQLInstall: true` so the task installs it. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `enableAutomaticCodeQLInstall` | — | boolean | `false` | `true`, `false` | No | Check the agent for CodeQL. Install the newest version when it is missing or out of date. |
| `cleanupOldAutomaticInstalls` | — | boolean | `false` | `true`, `false` | No. Shown when `enableAutomaticCodeQLInstall` = `true`. | After an automatic install, remove older CodeQL versions that this task installed. Copies placed on the agent by hand stay. |
| `languages` | — | pickList | — | `csharp`, `cpp`, `go`, `java`, `javascript`, `python`, `ruby`, `rust`, `swift` | No | Languages to analyze. Give several as a comma-separated list, for example `java, python`. |
| `querysuite` | — | pickList | `Select a query suite...` | `Select a query suite...`, `code-scanning`, `security-extended`, `security-experimental`, `security-and-quality` | No | Query suite to run. The placeholder `Select a query suite...` means the suite must come from a pipeline variable instead. |
| `buildtype` | — | pickList | `Manual` | `Manual`, `None` | No | `Manual` traces the build steps that run between this task and the analyze task. `None` analyzes the sources without a build. |
| `ram` | — | string | — | — | No | Memory limit for query evaluation, in MB. |
| `threads` | — | string | — | — | No | Threads for query evaluation. `0` uses one per core. `-N` leaves `N` cores free. |
| `codeqlpathstoignore` | — | string | — | — | No | Comma-separated paths, relative to `sourcesfolder`, to leave out. Applies to interpreted languages and to builds with `buildtype: None`. |
| `codeqlpathstoinclude` | — | string | — | — | No | Comma-separated paths, relative to `sourcesfolder`, to add. Applies to interpreted languages and to builds with `buildtype: None`. |
| `sourcesfolder` | — | string | — | — | No | Folder with the sources, relative to `$(Build.SourcesDirectory)`. When it is empty, `$(Build.SourcesDirectory)` is used. |
| `loglevel` | — | pickList | `_` | `0`, `1`, `2`, `_` | No | Log detail: `0` warning, `1` verbose, `2` debug, `_` the default (warning). |
| `configfilepath` | — | string | — | — | No | Absolute path of a CodeQL config file, for custom queries. |
| `codeqltoolsdirectory` | — | string | — | — | No | Absolute path of a CodeQL tools folder to use instead of the tool cache. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds CodeQL in the tool cache, or in `codeqltoolsdirectory`. With
   `enableAutomaticCodeQLInstall: true`, it installs the newest version when needed. No usable
   CodeQL fails the task.
3. It checks that `languages` and `querysuite` have values, from the inputs or from pipeline
   variables. Inputs win over variables. A missing language or query suite fails the task.
4. It creates the database under the agent's temp folder. With `buildtype: Manual`, it starts
   tracing so that later build steps in the job add to the database.
5. It saves the database location for `CodeScanAnalyze@1` in the same job.
6. A CodeQL command that exits with a non-zero code fails the task.

## Examples

Scan a Java build:

```yaml
steps:
  - task: CodeScanInit@1
    inputs:
      languages: java
      querysuite: security-extended
      enableAutomaticCodeQLInstall: true
  - task: MavenBuild@1
    inputs:
      mavenPOMFile: pom.xml
      goals: package
  - task: CodeScanAnalyze@1
```

Scan JavaScript and Python without a build, leaving out generated code:

```yaml
steps:
  - task: CodeScanInit@1
    inputs:
      languages: javascript, python
      querysuite: code-scanning
      buildtype: None
      codeqlpathstoignore: dist,vendor
  - task: CodeScanAnalyze@1
```

## Migrating

See [task-map](../migration/task-map.md).
