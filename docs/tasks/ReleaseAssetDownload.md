# ReleaseAssetDownload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Works against the git host behind a `git` connection: GitHub, GitLab, or another host
> through its adapter. The adapter turns each call into the host's own API.

## Purpose

Downloads the assets attached to a release on the git host, such as installers or binaries
that another repository publishes.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A `git` connection with read access to the repository. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connection` | — | connection:git | — | A `git` connection | Yes | Connection to the git host. |
| `userRepository` | — | string | — | `<owner>/<repo>` path on the host | Yes | Repository that holds the releases. |
| `defaultVersionType` | — | pickList | `latest` | `latest`, `specificVersion`, `specificTag` | Yes | `latest`: the newest release. `specificVersion`: the release named in `version`. `specificTag`: the release whose tag is `version`. |
| `version` | — | string | — | — | When `defaultVersionType` != `latest` | Release to download: its id or name for `specificVersion`, its tag for `specificTag`. |
| `itemPattern` | — | multiLine | `**` | minimatch patterns, one per line | No | Assets to download. `**` takes all of them. |
| `downloadPath` | — | filePath | `$(System.ArtifactsDirectory)` | — | Yes | Folder on the agent that receives the assets. |

## Outputs

None. The task cannot set variables.

## Behaviour

1. The adapter of `connection` lists the releases of `userRepository`.
2. It picks the release by `defaultVersionType` and `version`. Whether `specificVersion`
   matches the release id, its name or both depends on the host: TBD.
3. The agent downloads every asset whose name matches `itemPattern` into `downloadPath`.
4. The task fails when the repository or release does not exist, or the connection may not
   read it. A host without releases fails the task.

`System.ArtifactsDirectory` is not yet in the platform's variable list: TBD.

## Examples

```yaml
steps:
  - task: ReleaseAssetDownload@1
    inputs:
      connection: git-host
      userRepository: acme/cli-tools
      defaultVersionType: specificTag
      version: v3.2.0
      itemPattern: '*linux-amd64*'
      downloadPath: $(Pipeline.Workspace)/tools
```

## Migrating

See [task-map](../migration/task-map.md).
