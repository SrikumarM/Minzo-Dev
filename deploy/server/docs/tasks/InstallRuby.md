# InstallRuby@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Selects a Ruby version from the agent's tool cache, building it from source first on Linux when
it is missing, and can put it on `PATH` for the rest of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Requirements | To build a Ruby that is not in the tool cache, a Linux agent needs a C compiler, `make`, and the development files of OpenSSL, libyaml, zlib and libffi (on Debian and Ubuntu: `build-essential libssl-dev libyaml-dev zlib1g-dev libffi-dev`). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `versionSpec` | — | string | `>= 2.4` | A semver range or exact version, such as `3.3`, `3.3.6` or `>= 3.1` | Yes | Ruby version to use. Preview and release-candidate releases never match. |
| `addToPath` | — | boolean | `true` | `true`, `false` | No | Prepend the selected Ruby's `bin` folder to `PATH` for later steps. |

## Outputs

| Output | Meaning |
|---|---|
| `rubyLocation` | Folder of the selected Ruby installation. |

## Behaviour

1. Look under `$(Agent.ToolsDirectory)/Ruby/<version>/<arch>` for the newest cached version that
   fits `versionSpec`, and use it when there is one. The range is read as in `InstallNode@1`;
   an operator may stand apart from its version, as in `>= 2.4`.
2. When none fits, on Linux:
   1. Read the release index of the Ruby project, `https://cache.ruby-lang.org/pub/ruby/index.txt`,
      and take the newest release that fits.
   2. Download its source archive (`.tar.gz`) and check it against the sha256 the index
      publishes. A mismatch fails the task.
   3. Build it into the tool cache folder: `configure --prefix=<folder> --disable-install-doc`,
      `make -j<CPU count>`, `make install`, with the output in a collapsed group of the log.
      This takes several minutes on the first run; later jobs take the cached build. Then mark
      the folder complete. A failed build leaves no folder behind.
3. On Windows the task only selects from the tool cache, and fails when no cached version fits.
   Put a Ruby there by hand, such as an extracted RubyInstaller archive, as
   `Ruby/<version>/x64` with an empty `x64.complete` file beside it.
4. Set the `rubyLocation` output. With `addToPath: true`, prepend its `bin` folder to `PATH` for
   the later steps of the job.
5. The task fails when no release fits, or when the download or the build fails.

The reference task only selects from the tool cache; this one also fills the cache on Linux.
It does not use prebuilt archives: the public prebuilt Linux Rubies are built for one tool
cache folder, `/opt/hostedtoolcache`, and cannot find their own libraries from the agent's
`_work/_tool`. A source build puts each Ruby where it runs. Prebuilt archives from the server's
externals mirror wait for that mirror ([TD-101](../tech-debt.md#register),
[TD-175](../tech-debt.md#register)).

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
