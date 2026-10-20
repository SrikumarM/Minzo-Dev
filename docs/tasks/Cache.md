# Cache@1

> Status: design specification (Phase A). Not implemented yet.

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

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `key` | string | — | — | Yes | Cache key. `$(var)` macros expand first. Further key syntax, such as hashing file contents into the key: TBD. |
| `restoreKeys` | multiLine | TBD | One key per line | No | Fallback keys, tried in order when `key` has no exact hit. Matching rule (exact or prefix): TBD. |
| `path` | filePath | — | — | Yes | Folder to restore into and to save from. |
| `cacheHitVar` | string | TBD | A variable name | No | Name of a variable that receives the hit result. Its values: TBD. |

## Outputs

The variable named in `cacheHitVar`, when that input is set. Read it as
`$(<cacheHitVar value>)` or `variables['<cacheHitVar value>']`.

## Behaviour

1. Look for `key` in the cache scope of this pipeline and this branch.
2. No entry there: look for `key` in the scope of the pipeline's default branch.
3. Still no entry: try each of `restoreKeys` in order. The exact search order across keys
   and scopes is TBD.
4. On a hit, download the entry through a presigned URL and extract it into `path`.
5. Set the variable named in `cacheHitVar`.
6. A miss is not an error. The step succeeds and `path` stays as it was.
7. When `key` had no exact hit, the agent saves `path` under `key` in the current branch
   scope after the job's steps. When that save runs, and under which job results: TBD.

Whether a cache entry can be overwritten, and how long entries are kept: TBD.

Caches are a speed-up only. Do not use them to move build output between jobs; use
`PublishArtifact@1` for that.

## Examples

Cache npm's download folder:

```yaml
variables:
  npm_config_cache: $(Pipeline.Workspace)/.npm
steps:
  - task: Cache@1
    inputs:
      key: npm-$(Agent.OS)-v1
      restoreKeys: |
        npm-$(Agent.OS)
      path: $(npm_config_cache)
  - script: npm ci
```

Skip a restore step when the cache hit:

```yaml
steps:
  - task: Cache@1
    inputs:
      key: nuget-$(Agent.OS)-v1
      path: $(Pipeline.Workspace)/.nuget/packages
      cacheHitVar: NUGET_RESTORED
  - script: dotnet restore src/MyProdDotNetApp/MyProdDotNetApp.csproj
    condition: ne(variables['NUGET_RESTORED'], 'true')   # hit value format TBD
    env:
      NUGET_PACKAGES: $(Pipeline.Workspace)/.nuget/packages
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
