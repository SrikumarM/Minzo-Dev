# GitHostNuGetDownload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness only. It is not planned. Use `NuGetCli@1`, or `DotNetCli@1` with
> `command: restore`, with a package-feed connection to the git host's package registry
> instead.

## Purpose

Downloads one NuGet package, at a set version, from the package registry of a git host such
as GitHub, using the `dotnet` CLI.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A .NET SDK on the agent's `PATH`. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packageName` | — | string | — | — | Yes | ID of the package to download. |
| `version` | — | string | — | — | Yes | Version of the package to download. |
| `externalFeedCredentials` | `externalEndpoints` | connection:git | — | — | When `selectOrConfig` = `config` and `command` = `restore` | Git connection with a token that can read the git host's package registry. The source's condition names inputs that this task does not have, so it never applies. |
| `restoreDirectory` | `packagesDirectory` | string | — | — | No. Shown when `command` = `restore`. | Folder to download the package into. When it is empty, the default NuGet package cache is used. The source's condition names an input that this task does not have. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task writes a temporary `NuGet.config` for the git host's registry, with the token from
   `externalFeedCredentials`. It deletes the file when the step ends.
3. It restores `packageName` at `version` into `restoreDirectory`.
4. A package or version that the registry does not have fails the task. So does a non-zero
   exit code from `dotnet`.

## Examples

Download a shared build-tools package:

```yaml
steps:
  - task: GitHostNuGetDownload@1
    inputs:
      packageName: Acme.BuildTools
      version: 3.2.0
      externalFeedCredentials: github-packages
      restoreDirectory: $(Agent.TempDirectory)/packages
```

## Migrating

See [task-map](../migration/task-map.md).
