# InstallDuffle@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. There is no replacement task: the upstream Duffle project is archived.
> Install a maintained CNAB client from a `script` step instead.

## Purpose

Installs a version of Duffle, a command-line tool that builds and installs CNAB bundles, and
puts it on `PATH` for the rest of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `version` | — | string | `0.1.0-ralpha.4+dramallamabuie` | A Duffle release tag | Yes | Release to install. |
| `checkLatestVersion` | — | boolean | `false` | `true`, `false` | No | Ask the upstream project for its newest release that fits `version` on every run, instead of reusing a cached copy. |

## Outputs

None.

## Behaviour

1. With `checkLatestVersion: true`, query the upstream release list and pick the newest
   release that fits `version`. Otherwise use `version` as given.
2. Reuse a complete copy from the tool cache under `$(Agent.ToolsDirectory)` when there is
   one. Otherwise download the binary: from the server's externals mirror when it holds the
   file, from the upstream release page when it does not.
3. Store the binary in the tool cache, mark the folder complete, and prepend it to `PATH`
   for the later steps of the job.
4. The task fails when the release cannot be found or downloaded.

## Examples

```yaml
steps:
  - task: InstallDuffle@1
    inputs:
      version: 0.3.5-beta.1
  - script: duffle version
```

## Migrating

See [task-map](../migration/task-map.md).
