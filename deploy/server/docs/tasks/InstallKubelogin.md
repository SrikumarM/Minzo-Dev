# InstallKubelogin@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.

> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Installs kubelogin, a kubectl credential plugin that gets cluster tokens from a cloud
provider's identity service. Later steps use it when a kubeconfig points at a managed cluster
that signs users in through that service. The provider adapter decides which kubelogin build
the task installs and where its releases come from.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `kubeloginVersion` | — | string | `latest` | `latest`, or a release number such as `0.1.4` | No | Release to install. `latest` asks upstream for the newest release on each run. |
| `gitHubConnection` | — | connection:github | — | Name of a `github` connection | No | Connection used to call the release API with a token, so the anonymous rate limit does not stop the install. The token needs no scopes. |

## Outputs

None.

## Behaviour

1. Ask the provider adapter for the kubelogin project and its release list. Without an adapter
   the task fails at compile time.
2. Resolve `latest` to the newest release. Call the release API with the token from
   `gitHubConnection` when one is set, and anonymously otherwise. Anonymous calls can hit the
   rate limit and fail.
3. Reuse a complete copy from the tool cache under `$(Agent.ToolsDirectory)` when there is
   one. Otherwise download the archive: from the server's externals mirror when it holds the
   file, from the release page when it does not.
4. Extract `kubelogin` into the tool cache, mark the folder complete, and prepend it to `PATH`
   for the later steps of the job.
5. The task fails when the release cannot be found or downloaded.

## Examples

```yaml
steps:
  - task: InstallKubelogin@1
    inputs:
      kubeloginVersion: 0.1.4
      gitHubConnection: github-readonly
  - script: kubelogin --version
```

## Migrating

See [task-map](../migration/task-map.md).
