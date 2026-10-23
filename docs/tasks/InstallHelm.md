# InstallHelm@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Installs a Helm client version and puts it on `PATH` for the rest of the job, ready for
`HelmRun@1` or a script step.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `helmVersionToInstall` | — | string | `latest` | `latest`, or a semantic version such as `3.16.2` | No | Helm release to install. `latest` asks upstream for the newest stable release on each run. |

## Outputs

None.

## Behaviour

1. Resolve `latest` to the newest stable Helm release. Use any other value as given. A leading
   `v` is optional: TBD.
2. Reuse a complete copy from the tool cache under `$(Agent.ToolsDirectory)` when there is
   one.
3. Otherwise download the archive for the agent's OS and architecture: from the server's
   externals mirror when it holds the file, from the upstream release site when it does not.
   How `latest` resolves on an agent with no internet access: TBD.
4. Extract `helm` into the tool cache, mark the folder complete, and prepend it to `PATH` for
   the later steps of the job.
5. The task fails when the release cannot be found or downloaded.

## Examples

```yaml
steps:
  - task: InstallHelm@1
    inputs:
      helmVersionToInstall: 3.16.2
  - script: helm version --short
```

## Migrating

See [task-map](../migration/task-map.md).
