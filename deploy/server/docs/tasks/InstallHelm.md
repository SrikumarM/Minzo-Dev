# InstallHelm@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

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
| `helmVersionToInstall` | — | string | `latest` | `latest`, or a release number such as `3.16.2` or `v3.16.2` | No | Helm release to install. `latest` asks upstream for the newest stable release on each run. |

## Outputs

None.

## Behaviour

1. Resolve `latest` to the newest stable Helm release: the first line of
   `https://get.helm.sh/helm-latest-version`, read on every run, whatever the cache holds. That
   is the newest release of the newest major version, so `latest` moves to a new major version
   when Helm ships one; pin a version to stay on one. Use any other value as given. A leading
   `v` is optional: `3.16.2` and `v3.16.2` are the same release.
2. Reuse a complete copy from the tool cache, `$(Agent.ToolsDirectory)/helm/<version>/<arch>`,
   when there is one.
3. Otherwise download `https://get.helm.sh/helm-v<version>-<os>-<arch>.<tar.gz|zip>` and check
   it against the sha256 Helm publishes next to it (`.sha256sum`). A checksum that does not
   match fails the task; a missing checksum file is a warning. The server's externals mirror is
   not used yet ([TD-101](../tech-debt.md#register)). An agent with no internet access cannot
   resolve `latest` and fails; give it a pinned version that is already in its tool cache.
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
