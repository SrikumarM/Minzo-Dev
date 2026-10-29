# XcodeBuild@1

> Status: implemented after v1, in batch macOS ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)). Not yet run on a real Mac: its tests run it against fake `xcodebuild`, `xcpretty` and `security` programs ([TD-212](../tech-debt.md#register)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs `xcodebuild` to build, test or archive an Xcode workspace or project on macOS. It can also
export a signed app package, and run tests on simulators or devices.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS agents only ([agents.md](../agents.md#macos-install)). On another agent the step fails. |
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
| `xcodeVersion` | — | pickList | `default` | `8`, `9`, `10`, `11`, `12`, `13`, `14`, `15`, `16`, `26`, `default`, `specifyPath` | No | Xcode version to use. `default` keeps the agent's selected Xcode. A version number uses the Developer folder in the agent's `XCODE_<version>_DEVELOPER_DIR` environment variable. `specifyPath` uses `xcodeDeveloperDir`. |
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

1. The agent expands `$(var)` macros in the inputs. A `configuration` or `sdk` that still holds
   a macro, such as the default `$(SDK)` in a pipeline without an `SDK` variable, is left out.
2. The task selects Xcode from `xcodeVersion` by setting `DEVELOPER_DIR`: `xcodeDeveloperDir`
   for `specifyPath`, the folder in `XCODE_<version>_DEVELOPER_DIR` for a version number. An
   empty variable or a folder that does not exist fails the task. `default` leaves the Xcode that
   `xcode-select` selected, whose Developer folder the agent reports as the `xcode` capability.
3. It matches `xcWorkspacePath` under the repository root, folders included. No match fails the
   task. With more than one match it builds the first in path order and warns. A match that ends
   in `.xcodeproj` is passed as `-project`, any other as `-workspace`.
4. It runs `xcodebuild` in `workingDirectory` with `-workspace` or `-project`, `-scheme`,
   `-configuration`, `-sdk`, the `actions`, the test destinations, the signing settings and
   then `args`:
   - Destinations: `macOS` adds `-destination platform=macOS`. For simulators, each name in
     `destinationSimulators` adds `platform=<platform> Simulator,name=<name>`. For devices, each
     entry in `destinationDevices` adds `platform=<platform>,id=<entry>` when it is a UDID (24 or
     more hex digits and dashes), else `platform=<platform>,name=<entry>`. An empty list fails the
     task.
   - Signing: `nosign` adds `CODE_SIGNING_ALLOWED=NO`. `default` adds nothing. `manual` adds
     `CODE_SIGN_STYLE=Manual`, `CODE_SIGN_IDENTITY`, `PROVISIONING_PROFILE` (the UUID) and
     `PROVISIONING_PROFILE_SPECIFIER` (the name, else the UUID). `auto` adds
     `CODE_SIGN_STYLE=Automatic` and `DEVELOPMENT_TEAM`.
5. With `useXcpretty: true` and `xcpretty` on the agent's `PATH`, each `xcodebuild` call is piped
   through `xcpretty` with `xcprettyArgs`, under `bash -o pipefail`. When `xcpretty` is not on
   `PATH`, the task warns and shows the plain output.
6. With `packageApp: true`, which needs `scheme`, it runs `xcodebuild archive` with the same
   workspace, scheme, configuration, sdk, signing settings and `args`. The archive is
   `<archivePath>/<scheme>.xcarchive`; an `archivePath` ending in `.xcarchive` is used as it is,
   and an empty one means `workingDirectory`. Then it runs `xcodebuild -exportArchive` into
   `exportPath` with an export options plist and `exportArgs`. When `exportPath` still holds a
   macro, it is `output/<sdk>/<configuration>`. The export options:
   - `plist`: the file `exportOptionsPlist`.
   - `specify`: a plist the task writes with `method` from `exportMethod` and `teamID` from
     `exportTeamId`.
   - `auto`: a plist the task writes from the provisioning profile embedded in the archived app,
     which `security cms` decodes. `teamID` is the profile's team. `method` is `enterprise` for a
     profile for all devices (`developer-id` for a macOS app), `development` for a profile with
     devices that allows a debugger (always for a macOS app), `ad-hoc` for one with devices that
     does not, and `app-store` for one without devices. An archive without an embedded profile
     fails the task. Only the main app's profile is read ([TD-211](../tech-debt.md#register)).

   With `signingOption: manual` the written plist also has `signingStyle: manual`, and for
   `auto` a `provisioningProfiles` entry from the app's bundle ID to the profile's name.
7. With `publishJUnitResults: true`, `xcpretty` writes its JUnit report into
   `$(Agent.TempDirectory)`, and the task publishes it to the run's Tests tab under
   `testRunTitle`, also when `xcodebuild` failed. Without `xcpretty` nothing is published, and
   the task warns.
8. A non-zero exit code from `xcodebuild` fails the task, also when its output is piped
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
