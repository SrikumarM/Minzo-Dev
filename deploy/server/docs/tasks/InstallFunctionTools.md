# InstallFunctionTools@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.

> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Installs the local command-line tools for a cloud provider's serverless function apps, so later
steps can build, run and publish functions. The task has no connection input. The provider
adapter decides which provider's tool package it installs and where releases come from.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `version` | — | string | `latest` | `latest`, or a release number with or without a leading `v`, such as `4.0.6280` or `v4.0.6280` | No | Tool release to install. `latest` asks upstream for the newest release on each run. |

## Outputs

None.

## Behaviour

1. Ask the provider adapter for the tool package and its release list. Without an adapter the
   task fails at compile time.
2. Resolve `latest` to the newest release. Strip a leading `v` from any other value.
3. Reuse a complete copy from the tool cache under `$(Agent.ToolsDirectory)` when there is
   one. Otherwise download the package: from the server's externals mirror when it holds the
   file, from the provider's release site when it does not.
4. Extract the package into the tool cache, mark the folder complete, and prepend it to `PATH`
   for the later steps of the job.
5. The task fails when the release cannot be found or downloaded.

## Examples

```yaml
steps:
  - task: InstallFunctionTools@1
    inputs:
      version: latest
  - script: func --version
```

## Migrating

See [task-map](../migration/task-map.md).
