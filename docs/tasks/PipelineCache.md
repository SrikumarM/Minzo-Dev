# PipelineCache@1

> Status: design specification (Phase A). Not implemented yet.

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
  matching files. Relative paths resolve against `$(System.DefaultWorkingDirectory)`. A comma
  separates several globs in one segment.
- Any other segment is literal text.

## Outputs

The variable named in `cacheHitVar`, when that input is set:

| Value | Meaning |
|---|---|
| `true` | Exact hit on `key`. |
| `inexact` | Hit on one of `restoreKeys`. |
| `false` | Miss. |

Read it as `$(<cacheHitVar value>)` or `variables['<cacheHitVar value>']`.

## Behaviour

1. Resolve `key` by the key rules.
2. Look for `key` in the cache scope of this pipeline and this branch.
3. No entry there: look for `key` in the scope of the pipeline's default branch.
4. Still no entry: try each line of `restoreKeys` in order, as a prefix. For each prefix, the
   branch scope comes first, then the default-branch scope. Within a scope, the newest entry
   whose key starts with the prefix wins.
5. On a hit, download the entry through a presigned URL and extract it into `path`.
6. Set the variable named in `cacheHitVar`.
7. A miss is not an error. The step succeeds and `path` stays as it was.
8. When `key` had no exact hit, a post-job step archives `path` and uploads it under `key` in
   the current branch scope, through a presigned PUT. It runs only when every earlier step of
   the job succeeded.
9. An entry never changes after it is saved. When two jobs save the same key, the first save
   wins and the second is skipped. How long entries are kept: TBD.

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
