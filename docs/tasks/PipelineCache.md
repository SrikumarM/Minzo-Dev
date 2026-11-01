# PipelineCache@1

> Status: implemented in milestone M12. No route purges a cache entry yet: change the key
> ([TD-73](../tech-debt.md#register)).

> Tier: T1. Implemented in v1.

## Purpose

Restores a folder, such as a package cache, from object storage by key, and saves it under that
key when there was no exact hit. Caches are scoped to the pipeline and branch, and fall back to
the pipeline's default branch.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Credentials | None on the agent. The server hands out presigned URLs for cache reads and writes. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `key` | — | string | — | Segments separated by `\|` | Yes | Identity of the cache entry. See the key rules below. If keys with many segments keep missing, hash the segments into one shorter key. |
| `path` | — | string | — | One folder; no wildcards | Yes | Folder to restore into and to save from. Absolute, or relative to `$(System.DefaultWorkingDirectory)`. `$(var)` macros expand. |
| `cacheHitVar` | — | string | — | A variable name | No | Variable that receives the restore result: `true`, `inexact` or `false`. |
| `restoreKeys` | — | multiLine | — | One key prefix per line | No | Fallback prefixes, tried in order when `key` has no exact hit. |

Key rules:
- The agent expands `$(var)` macros, then splits the key on `|`.
- A segment in double quotes is literal text.
- A segment that names a file path or a glob is replaced by a hash of the contents of the
  matching files: the SHA-256 of the list of each file's SHA-256, in sorted path order.
  Relative paths resolve against `$(System.DefaultWorkingDirectory)`. A comma separates
  several globs in one segment. Wildcards do not match names that start with `.`.
- Any other segment, including a path or glob that matches no file, is literal text.
- A segment of `key` or of a `restoreKeys` line whose matching files cannot be walked or read,
  such as a link to a missing file, makes the restore a logged miss that names the segment. The
  step succeeds, `cacheHitVar` is `false`, and the post-job step saves nothing.
- A key or a restore key is at most 1,024 bytes once resolved.

## Outputs

The variable named in `cacheHitVar`, when that input is set:

| Value | Meaning |
|---|---|
| `true` | Exact hit on `key`. |
| `inexact` | Hit on one of `restoreKeys`. |
| `false` | Miss. |

Read it as `$(<cacheHitVar value>)` or `variables['<cacheHitVar value>']`.

## Behaviour

1. Resolve `key` by the key rules. The post-job step reuses this key, so a lock file that a
   later step changes does not change where the cache is saved.
2. Look for `key` in the cache scope of this pipeline and this run's source branch. A pull
   request run's branch is `refs/pull/<n>/head`.
3. No entry there: look for `key` in the scope of the pipeline's default branch.
4. Still no entry: try each line of `restoreKeys` in order, as a prefix. For each prefix, the
   branch scope comes first, then the default-branch scope. Within a scope, the newest entry
   whose key starts with the prefix wins.
5. On a hit, download the entry through a presigned URL to a file under
   `$(Agent.TempDirectory)`, check its size and its entries, and only then extract it into
   `path`, over the files there.
6. Set the variable named in `cacheHitVar`.
7. A miss is not an error. The step succeeds and `path` stays as it was. A failed lookup or
   download counts as a miss and is logged. Each download or upload attempt has a deadline of
   2 minutes plus 1 second per MiB of the entry. A download past its deadline is a logged miss
   and is not tried again; an upload past its deadline is the failed save of step 8.
8. The server adds a step named `Post-job: <display name>` after the job's last step, one per
   `PipelineCache@1` step, the newest first, with the condition `succeeded()`. So it runs only
   when every earlier step of the job succeeded or succeeded with issues. When `key` had no
   exact hit, it archives `path` and uploads it under `key` in the run's branch scope, through
   a presigned PUT. A failed save is a logged warning and never fails the job.
9. An entry never changes after it is saved, and holds at most 5 GiB. When two jobs save the
   same key, the first save wins and the second is skipped.
10. An entry is removed when the retention policy says: `cacheDays` after it was saved (default 7 days), whether or not it was restored since, or, least recently used first, once the pipeline's cache passes `cacheMaxMb` ([ADR 0037](../adr/0037-retention-policy-and-pruner.md)). No
    route removes one sooner: when an entry is bad, change the key
    ([TD-73](../tech-debt.md#register)).

A run of a pull request from a fork makes no cache request: its step sets `cacheHitVar` to
`false`, and its post-job step saves nothing. The server refuses a fork's cache requests too,
so a fork can neither read what trusted runs cached nor plant an entry that they restore.

Caches are a speed-up only. Do not use them to move build output between jobs; use
`ArtifactPublish@1` for that.

## Examples

Cache npm's download folder, keyed on the lock file:

```yaml
variables:
  npm_config_cache: $(Pipeline.Workspace)/.npm
steps:
  - task: PipelineCache@1
    inputs:
      key: 'npm | "$(Agent.OS)" | package-lock.json'
      restoreKeys: |
        npm | "$(Agent.OS)"
      path: $(npm_config_cache)
  - script: npm ci
```

Skip a restore step on an exact hit:

```yaml
steps:
  - task: PipelineCache@1
    inputs:
      key: 'nuget | "$(Agent.OS)" | **/packages.lock.json'
      path: $(Pipeline.Workspace)/.nuget/packages
      cacheHitVar: NUGET_RESTORED
  - script: dotnet restore src/MyProdDotNetApp/MyProdDotNetApp.csproj
    condition: ne(variables['NUGET_RESTORED'], 'true')
    env:
      NUGET_PACKAGES: $(Pipeline.Workspace)/.nuget/packages
```

## Migrating

See [task-map](../migration/task-map.md).
