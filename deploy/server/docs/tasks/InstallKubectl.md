# InstallKubectl@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Installs a kubectl client version and puts it on `PATH` for the rest of the job, ready for
`KubectlRun@1` or a script step.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `kubectlVersion` | — | string | `latest` | `latest`, or a release number such as `1.31.2` or `v1.31.2` | No | Client release to install. `latest` asks upstream for the newest stable release on each run. |

## Outputs

None.

## Behaviour

1. Resolve `latest` to the newest stable kubectl release: the content of
   `https://dl.k8s.io/release/stable.txt`, read on every run, whatever the cache holds. Use any
   other value as given; a leading `v` is optional.
2. Reuse a complete copy from the tool cache, `$(Agent.ToolsDirectory)/kubectl/<version>/<arch>`,
   when there is one.
3. Otherwise download `https://dl.k8s.io/release/v<version>/bin/<os>/<arch>/kubectl` (or
   `kubectl.exe`) and check it against the sha256 published next to it (`.sha256`). A checksum
   that does not match fails the task; a missing checksum file is a warning. The server's
   externals mirror is not used yet ([TD-101](../tech-debt.md#register)). An agent with no
   internet access cannot resolve `latest` and fails; give it a pinned version that is already
   in its tool cache.
4. Store `kubectl` in the tool cache, mark the folder complete, and prepend it to `PATH` for
   the later steps of the job.
5. The task fails when the release cannot be found or downloaded.

## Examples

Match the client to the cluster's minor version:

```yaml
steps:
  - task: InstallKubectl@1
    inputs:
      kubectlVersion: 1.30.6
  - script: kubectl version --client
```

## Migrating

See [task-map](../migration/task-map.md).
