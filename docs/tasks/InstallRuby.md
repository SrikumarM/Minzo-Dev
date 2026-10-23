# InstallRuby@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Selects a Ruby version from the agent's tool cache and can put it on `PATH` for the rest of
the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `versionSpec` | — | string | `>= 2.4` | A semver range or exact version, such as `3.3` or `>= 3.1` | Yes | Ruby version to use. |
| `addToPath` | — | boolean | `true` | `true`, `false` | No | Prepend the selected Ruby's `bin` folder to `PATH` for later steps. |

## Outputs

| Output | Meaning |
|---|---|
| `rubyLocation` | Folder of the selected Ruby installation. |

## Behaviour

1. Look under `$(Agent.ToolsDirectory)/Ruby` for the newest cached version that fits
   `versionSpec`.
2. When none fits, the agent can fetch a prebuilt Ruby archive from the server's externals
   mirror into the tool cache. Whether the task also downloads from the internet, and from
   where: TBD. The task fails when no version is found.
3. Set the `rubyLocation` output. With `addToPath: true`, prepend its `bin` folder to `PATH` for
   the later steps of the job.

## Examples

```yaml
steps:
  - task: InstallRuby@1
    inputs:
      versionSpec: '>= 3.2'
  - script: bundle install && bundle exec rake
```

## Migrating

See [task-map](../migration/task-map.md).
