# NuGetPush@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `NuGetCli@1` with `command: push` instead.

## Purpose

Pushes `.nupkg` files to a NuGet feed with `nuget push`, using a chosen version of `nuget.exe`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows |
| Automatic demands | `Cmd` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `searchPattern` | — | string | `**/*.nupkg;-:**/packages/**/*.nupkg;-:**/*.symbols.nupkg` | Paths or globs, separated by `;`. A leading `-:` excludes. | Yes | `.nupkg` files to push. |
| `nuGetFeedType` | — | pickList | `external` | `external` (a NuGet server reached through a connection), `internal` (a feed given by URL) | Yes | Kind of target feed. |
| `connectedServiceName` | — | connection:package-feed | — | One `package-feed` connection | Yes, when `nuGetFeedType` = `external` | Connection to the NuGet server. Its token is used as the API key. |
| `feedName` | — | string | — | A feed URL | Yes, when `nuGetFeedType` = `internal` | URL of the feed to push to. The task takes the token from the `package-feed` connection whose URL matches: TBD. |
| `nuGetAdditionalArgs` | — | string | — | — | No | Extra arguments for `nuget push`. |
| `verbosity` | — | pickList | `-` | `-`, `Quiet`, `Normal`, `Detailed` | No | NuGet log level. `-` leaves the NuGet default. |
| `nuGetVersion` | — | pickList | `3.3.0` | `3.3.0`, `3.5.0.1829`, `4.0.0.2283`, `custom` | Yes | `nuget.exe` version to use. `custom` uses the file in `nuGetPath`. |
| `nuGetPath` | — | filePath | — | — | No | Path to a `nuget.exe`. When set, it overrides `nuGetVersion`. |
| `continueOnEmptyNupkgMatch` | — | boolean | `false` | `true`, `false` | No | Succeed instead of failing when `searchPattern` matches no file. |

## Outputs

None.

## Behaviour

1. Match `searchPattern`. No file matches: the task fails, unless
   `continueOnEmptyNupkgMatch: true`, in which case it succeeds and pushes nothing.
2. Choose `nuget.exe`: `nuGetPath` when set, otherwise the `nuGetVersion` copy.
3. Choose the target and token: `connectedServiceName` for `external`, or `feedName` for
   `internal`.
4. Run `nuget push` for each file with the token as the API key, `-Verbosity` unless
   `verbosity` is `-`, and `nuGetAdditionalArgs`. The secret masker hides the token.
5. A non-zero exit code from `nuget.exe` fails the task.

## Examples

```yaml
steps:
  - task: NuGetPush@1
    inputs:
      searchPattern: $(Build.ArtifactStagingDirectory)/**/*.nupkg
      nuGetFeedType: external
      connectedServiceName: nuget-partner
      nuGetVersion: 4.0.0.2283
```

## Migrating

See [task-map](../migration/task-map.md).
