# DependencyScan@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> Needs a platform code-scanning store to hold and show the findings. The platform has none
> yet, so this task is backlog.

## Purpose

Scans the open-source packages that the repository depends on, directly and through other
packages, for known vulnerabilities. It sends the findings to the platform's code-scanning
store.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `directoryExclusionList` | — | string | — | Relative folder paths or folder glob patterns, separated by `;` | No | Folders to leave out of the scan. Empty scans everything under the sources folder. |

## Outputs

None.

## Behaviour

1. Walk `$(Build.SourcesDirectory)`, skipping the folders that `directoryExclusionList`
   matches.
2. Detect the package manifests and lock files of the supported ecosystems, and build the
   dependency graph from them. Supported ecosystems: TBD.
3. Match every resolved package version against a vulnerability database. Which database, and
   how a self-hosted server keeps it up to date: TBD.
4. Upload the findings to the code-scanning store, tagged with the run, commit and branch.
5. Whether findings fail the task, or only show in the store: TBD.

## Examples

```yaml
steps:
  - checkout: self
  - task: DependencyScan@1
    inputs:
      directoryExclusionList: 'samples;tests/fixtures/**'
```

## Migrating

See [task-map](../migration/task-map.md).
