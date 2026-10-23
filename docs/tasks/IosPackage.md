# IosPackage@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness only. It is not planned. Use `XcodeBuild@1` with `packageApp: true`
> instead.

## Purpose

Turns an `.app` from an earlier Xcode build into an `.ipa` file with `xcrun`. It works only
with Xcode 7 or older.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS only |
| Requirements | Xcode 7 or older, and the provisioning profile installed on the agent. |
| Automatic demands | `xcode` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `appName` | — | string | `name.app` | — | Yes | File name of the `.app` bundle to package. |
| `ipaName` | — | string | `name.ipa` | — | Yes | File name of the `.ipa` to create. |
| `provisioningProfile` | — | string | — | — | Yes | Name of the provisioning profile to embed. |
| `sdk` | — | string | `iphoneos` | — | Yes | SDK the app was built with. |
| `appPath` | — | string | `$(SDK)/$(Configuration)/build.sym/$(Configuration)-$(SDK)` | — | Yes | Folder that holds the `.app` bundle. |
| `ipaPath` | — | string | `$(SDK)/$(Configuration)/build.sym/$(Configuration)-$(SDK)/output` | — | Yes | Folder to write the `.ipa` into. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task looks for `appName` in `appPath`. When it is missing, the task fails.
3. It runs `xcrun -sdk <sdk> PackageApplication`, with the profile, and writes `ipaName` to
   `ipaPath`.
4. A non-zero exit code from `xcrun` fails the task. Xcode 8 and later lack the packaging tool,
   so the task fails there.

## Examples

Package the output of an old Xcode build:

```yaml
steps:
  - task: IosPackage@1
    inputs:
      appName: Acme.app
      ipaName: Acme.ipa
      provisioningProfile: Acme Ad Hoc
      sdk: iphoneos
      appPath: build/Release-iphoneos
      ipaPath: $(Build.ArtifactStagingDirectory)
```

## Migrating

See [task-map](../migration/task-map.md).
