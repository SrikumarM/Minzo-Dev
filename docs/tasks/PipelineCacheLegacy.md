# PipelineCacheLegacy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source: spec only, not planned.

> Kept for completeness. Use `PipelineCache@1` instead.

## Purpose

The earlier form of the key-based cache. It restores and saves a folder like
`PipelineCache@1`, but its hit variable has no `inexact` value.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Credentials | None on the agent. The server hands out presigned URLs. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `key` | — | string | — | Segments separated by `\|` | Yes | Identity of the cache entry. Same key rules as `PipelineCache@1`. |
| `path` | — | string | — | One folder; no wildcards | Yes | Folder to restore into and to save from. Absolute, or relative to `$(System.DefaultWorkingDirectory)`. |
| `cacheHitVar` | — | string | — | A variable name | No | Variable set to `true` when an entry was restored, and to `false` otherwise. |
| `restoreKeys` | — | multiLine | — | One key prefix per line | No | Fallback prefixes, tried in order when `key` has no exact hit. |

## Outputs

The variable named in `cacheHitVar`: `true` or `false`.

## Behaviour

1. The task behaves like `PipelineCache@1`: same scopes, same restore order, same save rule,
   same storage.
2. The one difference: a hit on a `restoreKeys` prefix sets `cacheHitVar` to `true`, not
   `inexact`.

## Examples

```yaml
steps:
  - task: PipelineCacheLegacy@1
    inputs:
      key: 'pip | "$(Agent.OS)" | requirements.txt'
      path: $(Pipeline.Workspace)/.pip
      cacheHitVar: PIP_RESTORED
```

## Migrating

See [task-map](../migration/task-map.md).
