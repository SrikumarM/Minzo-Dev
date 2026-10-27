# XcodeBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Runs `xcodebuild` to build, test or archive an Xcode workspace or project on macOS. It can also
export a signed app package, and run tests on simulators or devices.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS only |
| Requirements | Xcode on the agent. For signing, a certificate and provisioning profile installed first, for example with `InstallSigningCertificate@1` and `InstallProvisioningProfile@1`. |
| Automatic demands | `xcode` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `actions` | — | string | `build` | — | Yes | `xcodebuild` actions to run, separated by spaces, for example `clean build` or `test`. |
| `configuration` | — | string | `$(Configuration)` | — | No | Build configuration, for example `Release`. |
| `sdk` | — | string | `$(SDK)` | — | No | SDK to build against, for example `iphoneos` or `iphonesimulator`. |
| `xcWorkspacePath` | — | filePath | `**/*.xcodeproj/project.xcworkspace` | — | No | Workspace or project to build, as a path or glob pattern relative to the repository root. |
| `scheme` | — | string | — | — | No | Scheme to build. Needed for workspaces. |
| `xcodeVersion` | — | pickList | `default` | `8`, `9`, `10`, `11`, `12`, `13`, `default`, `specifyPath` | No | Xcode version to use. `default` keeps the agent's selected Xcode. `specifyPath` uses `xcodeDeveloperDir`. |
| `xcodeDeveloperDir` | — | string | — | — | No. Shown when `xcodeVersion` = `specifyPath`. | Developer folder of the Xcode to use, for example `/Applications/Xcode_16.app/Contents/Developer`. |
| `packageApp` | — | boolean | `false` | `true`, `false` | No | Archive the build and export an app package. |
| `archivePath` | — | filePath | — | — | No. Shown when `packageApp` = `true`. | Folder for the `.xcarchive`. |
| `exportPath` | — | filePath | `output/$(SDK)/$(Configuration)` | — | No. Shown when `packageApp` = `true`. | Folder for the exported package. |
| `exportOptions` | — | pickList | `auto` | `auto`, `plist`, `specify` | No. Shown when `packageApp` = `true`. | How to get the export settings. `auto` reads them from the archive's signing. `plist` uses a file. `specify` uses `exportMethod` and `exportTeamId`. |
| `exportMethod` | — | string | `development` | — | When `exportOptions` = `specify` | Export method, for example `app-store`, `ad-hoc`, `enterprise` or `development`. |
| `exportTeamId` | — | string | — | — | No. Shown when `exportOptions` = `specify`. | Developer team ID for the export. |
| `exportOptionsPlist` | — | filePath | — | — | When `exportOptions` = `plist` | Path of the export options plist. |
| `exportArgs` | — | string | — | — | No. Shown when `packageApp` = `true`. | Extra arguments for the export call. |
| `signingOption` | — | pickList | `nosign` | `nosign`, `default`, `manual`, `auto` | No | How to sign. `nosign` turns signing off. `default` keeps the project's settings. `manual` uses the identity and profile below. `auto` uses automatic signing with `teamId`. |
| `signingIdentity` | — | string | — | — | No. Shown when `signingOption` = `manual`. | Signing identity to use, for example `Apple Distribution: Acme Ltd`. |
| `provisioningProfileUuid` | — | string | — | — | No. Shown when `signingOption` = `manual`. | UUID of the provisioning profile. |
| `provisioningProfileName` | — | string | — | — | No. Shown when `signingOption` = `manual`. | Name of the provisioning profile. |
| `teamId` | — | string | — | — | No. Shown when `signingOption` = `auto`. | Developer team ID for automatic signing. |
| `destinationPlatformOption` | — | pickList | `default` | `default`, `iOS`, `tvOS`, `macOS`, `custom` | No | Platform to test on. `default` uses the destination in `args`, if any. `custom` uses `destinationPlatform`. |
| `destinationPlatform` | — | string | — | — | No. Shown when `destinationPlatformOption` = `custom`. | Name of the custom destination platform. |
| `destinationTypeOption` | — | pickList | `simulators` | `simulators`, `devices` | No. Shown when `destinationPlatformOption` is not `default` or `macOS`. | Test on simulators or on connected devices. |
| `destinationSimulators` | — | string | — | — | No. Shown when `destinationPlatformOption` is not `default` or `macOS`, and `destinationTypeOption` = `simulators`. | Simulators to test on, separated by commas, for example `iPhone 16,iPad Air (5th generation)`. |
| `destinationDevices` | — | string | — | — | No. Shown when `destinationPlatformOption` is not `default` or `macOS`, and `destinationTypeOption` = `devices`. | Device names or UDIDs to test on, separated by commas. |
| `args` | — | string | — | — | No | Extra arguments for `xcodebuild`. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder `xcodebuild` runs in. When it is empty, the repository root is used. |
| `useXcpretty` | — | boolean | `true` | `true`, `false` | No | Format the output with `xcpretty`. |
| `xcprettyArgs` | — | string | — | — | No. Shown when `useXcpretty` = `true`. | Extra arguments for `xcpretty`. |
| `publishJUnitResults` | — | boolean | `false` | `true`, `false` | No | Publish the test results to the run. Needs `useXcpretty: true`. |
| `testRunTitle` | — | string | — | — | No. Shown when `publishJUnitResults` = `true`. | Name of the published test run. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task selects Xcode from `xcodeVersion` by setting `DEVELOPER_DIR`. A requested version
   that is not installed fails the task.
3. It matches `xcWorkspacePath`. No match fails the task.
4. It runs `xcodebuild` with `actions`, `-configuration`, `-sdk`, `-workspace` or `-project`,
   `-scheme`, the signing settings, the test destinations and `args`. With `useXcpretty: true`,
   the output goes through `xcpretty`.
5. With `packageApp: true`, it archives to `archivePath` and exports to `exportPath` with the
   chosen export settings.
6. With `publishJUnitResults: true`, it publishes the JUnit file written by `xcpretty`.
7. A non-zero exit code from `xcodebuild` fails the task, also when its output is piped
   through `xcpretty`.

## Examples

Run unit tests on a simulator:

```yaml
steps:
  - task: XcodeBuild@1
    inputs:
      actions: test
      xcWorkspacePath: Acme.xcworkspace
      scheme: Acme
      sdk: iphonesimulator
      configuration: Debug
      destinationPlatformOption: iOS
      destinationSimulators: iPhone 16
      publishJUnitResults: true
```

Archive and export a signed package for the store:

```yaml
steps:
  - task: XcodeBuild@1
    inputs:
      actions: build
      xcWorkspacePath: Acme.xcworkspace
      scheme: Acme
      sdk: iphoneos
      configuration: Release
      signingOption: manual
      signingIdentity: $(APPLE_SIGNING_IDENTITY)
      provisioningProfileUuid: $(APPLE_PROFILE_UUID)
      packageApp: true
      exportOptions: specify
      exportMethod: app-store
      exportTeamId: ABCDE12345
      exportPath: $(Build.ArtifactStagingDirectory)/ipa
```

## Migrating

See [task-map](../migration/task-map.md).
