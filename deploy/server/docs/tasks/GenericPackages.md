# GenericPackages@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> This task needs a platform package feed that can store generic (any-file) packages. That feed
> does not exist yet, so the task is backlog. Until then, publish files as run artifacts with
> `ArtifactPublish@1`.

## Purpose

Downloads or publishes a generic package: a named, versioned set of files of any type, kept in a
platform package feed.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `command` | — | pickList | `download` | `download`, `publish` | Yes | Download a package from the feed, or publish one to it. |
| `federatedFeedConnection` | `feedConnection` | connection:package-feed | — | One `package-feed` connection | No | Connection whose identity the task uses instead of the job's own identity, for example to reach a feed of another platform instance. |
| `organization` | — | string | — | — | No. Shown when `feedConnection` is not empty. | Owner of the feed when it is not this platform instance. Empty means the current one. How the platform names an owner: TBD. |
| `feed` | — | string | — | `feed`, or `project/feed` for a project-scoped feed | Yes | Feed that holds the package. |
| `packageName` | — | string | — | Lower-case letters, digits and `-` | Yes | Package to download or publish. |
| `packageVersion` | — | string | — | A version, or for `download` a wildcard such as `*`, `1.*` or `1.2.*` | No | Version to get or publish. Needed for `download`. For `publish`, set this or `versionIncrement`, not both. Wildcards do not match pre-release versions. |
| `versionIncrement` | — | pickList | — | `major`, `minor`, `patch` | No. Shown when `command` = `publish`. | Publish the next version after the latest one in the feed, raising this part. Cannot be combined with `packageVersion`. |
| `directory` | — | filePath | `$(System.DefaultWorkingDirectory)` | — | Yes | For `download`, the folder to put the files in. For `publish`, the folder whose files make up the package. |
| `packageDescription` | — | string | — | — | No. Shown when `command` = `publish`. | Description of the package, or of what changed in this version. |

## Outputs

Read them as `$(<stepName>.<output>)`.

| Output | Description |
|---|---|
| `packageName` | Name of the published package. Set only for `publish`. |
| `packageVersion` | Version of the published package. Set only for `publish`. Most useful with `versionIncrement`, where the version is worked out at run time. |

## Behaviour

1. Authenticate with `federatedFeedConnection` when set, otherwise with the job's own
   identity.
2. `download`:
   - Resolve `packageVersion`. A wildcard picks the highest matching version that is not a
     pre-release. No match fails the task.
   - Fetch the files into `directory`.
3. `publish`:
   - `packageVersion` and `versionIncrement` both set, or both empty: the task fails.
   - With `versionIncrement`, read the latest version in the feed and raise the chosen part.
     A package with no versions yet starts at `1.0.0` (`major`), `0.1.0` (`minor`) or `0.0.1`
     (`patch`).
   - Upload every file under `directory`, with `packageDescription`.
   - Set the `packageName` and `packageVersion` outputs.
4. Publishing a version that already exists fails the task.

## Examples

Publish the next minor version, then use the version in a later step:

```yaml
steps:
  - task: GenericPackages@1
    name: pkg
    inputs:
      command: publish
      feed: tools
      packageName: deploy-scripts
      versionIncrement: minor
      directory: $(Build.SourcesDirectory)/scripts
  - script: echo "Published $(pkg.packageVersion)"
```

Download the newest 2.x version:

```yaml
steps:
  - task: GenericPackages@1
    inputs:
      command: download
      feed: tools
      packageName: deploy-scripts
      packageVersion: 2.*
      directory: $(Agent.TempDirectory)/scripts
```

## Migrating

See [task-map](../migration/task-map.md).
