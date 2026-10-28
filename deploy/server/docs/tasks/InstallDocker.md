# InstallDocker@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Puts a chosen version of the docker CLI on the agent, so later steps in the job, such as
`ContainerImage@1`, use that client. It installs the client only, not a docker daemon.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

The installed CLI still needs a reachable docker daemon. Installing a daemon is out of scope.

## Inputs

`—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `dockerVersion` | — | string | `latest` | `latest`, or a docker CLI release number, with or without a leading `v` | Yes | Client version to install. `latest` is the newest release of the channel. |
| `releaseType` | — | pickList | `stable` | `stable`, `edge`, `test`, `nightly` | No | Release channel the version comes from. `nightly` has no Windows builds. |

## Outputs

None.

## Behaviour

1. With `dockerVersion: latest`, the default, read the channel's folder listing,
   `https://download.docker.com/<linux|win>/static/<releaseType>/<x86_64|aarch64>/`, and take
   the newest release in it; the `stable` channel counts only releases without a pre-release
   part. The reference task defaults to `17.09.0-ce`, which current docker engines refuse
   (its API version is too old) and which has no `docker compose`, so this default differs on
   purpose. A version older than 20.10 still installs, with a warning that says so.
2. Look for `dockerVersion` in the tool cache, `$(Agent.ToolsDirectory)/docker/<version>/<arch>`.
   A complete cached copy is used as it is. The release number alone names the cache folder:
   one release number is one build, whichever channel it came from.
3. Otherwise download the static archive for the agent's OS and architecture from the upstream
   site: `https://download.docker.com/<linux|win>/static/<releaseType>/<x86_64|aarch64>/docker-<version>.<tgz|zip>`.
   After a network or server error the download is tried twice more. The server's externals
   mirror is not used yet ([TD-101](../tech-debt.md#register)), so the agent needs access to
   that site, through the service's proxy settings when it has one.
4. The site publishes no checksums for these archives, so the download is not verified and
   the task logs a warning. A `docker-<version>.<tgz|zip>.sha256` file next to the archive, as
   a mirror may publish, is checked, and a mismatch fails the task. A 404 or 403 for that file
   counts as not published.
5. Copy only the client, `docker` or `docker.exe`, into the tool cache and mark the folder
   complete, so a partial copy is never used. The engine and its helpers in the same archive
   are left out.
6. Prepend the folder that holds `docker` to `PATH` for the later steps of the job.
   `ContainerImage@1`, `ComposeServices@1`, `ImageBuild@1` and `ImageStructureTest@1` look
   `docker` up on the step's `PATH`, so they run this client.
7. The task fails when the version does not exist in the channel, when `nightly` is asked for
   on Windows, or when the download fails.

## Examples

Pin the client before building an image:

```yaml
steps:
  - task: InstallDocker@1
    inputs:
      dockerVersion: 27.3.1
  - script: docker version && docker build -t orders-api:$(Build.BuildNumber) .
    displayName: Build image with the pinned client
```

## Migrating

See [task-map](../migration/task-map.md).
