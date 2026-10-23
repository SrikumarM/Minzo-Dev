# MobileAppDistribute@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Uploads a mobile or desktop app build to a hosted app-distribution service and releases it to tester groups or to a store. It can also upload debug symbols, so crash reports show readable stack traces.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | TBD. Set by the provider adapter (for example a cloud CLI or SDK on the agent). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `serverEndpoint` | — | `connection:cloud` | — | — | Yes | Connection to the app-distribution service. |
| `appSlug` | — | `string` | — | — | Yes | App identifier, in the form `{owner}/{app}`. |
| `appFile` | `app` | `filePath` | — | — | Yes | Path to the binary to release, such as an APK, AAB or IPA file. |
| `buildVersion` | — | `string` | — | — | No | Version to record for the upload. Used only for `.zip` and `.msi` desktop builds. |
| `symbolsOption` | `symbolsType` | `pickList` | `Apple` | `Apple`, `Android`, `UWP` | No | Kind of debug symbols to upload. |
| `symbolsPath` | — | `filePath` | — | — | No. Shown when `symbolsOption` = `AndroidNative` or `symbolsOption` = `Windows` | Folder that holds the symbols. |
| `appxsymPath` | — | `filePath` | — | — | No. Shown when `symbolsOption` = `UWP` | Path to the `.appxsym` symbols file. Wildcards are allowed. |
| `symbolsDsymFiles` | `dsymPath` | `filePath` | — | — | No. Shown when `symbolsOption` = `Apple` | Path to the dSYM folder. Wildcards are allowed. |
| `symbolsMappingTxtFile` | `mappingTxtPath` | `filePath` | — | — | No. Shown when `symbolsOption` = `Android` | Path to the Android `mapping.txt` file. |
| `nativeLibrariesPath` | — | `filePath` | — | — | No. Shown when `symbolsOption` = `Android` | Path to extra native libraries to upload, such as `.so` files. |
| `symbolsIncludeParentDirectory` | `packParentFolder` | `boolean` | — | — | No. Shown when `symbolsOption` = `Apple` | Also upload everything in the parent folder of the symbols. React Native apps need this. |
| `releaseNotesOption` | `releaseNotesSelection` | `pickList` | `input` | `input`, `file` | Yes | Where the release notes come from: typed in (`input`) or a file (`file`). |
| `releaseNotesInput` | — | `multiLine` | — | — | Yes. Shown when `releaseNotesOption` = `input` | Release notes text. |
| `releaseNotesFile` | — | `filePath` | — | — | Yes. Shown when `releaseNotesOption` = `file` | UTF-8 text file that holds the release notes. |
| `isMandatory` | — | `boolean` | `false` | — | No | Make testers install this release before they can go on using the app. |
| `destinationType` | — | `pickList` | `groups` | `groups`, `store` | Yes | Release to tester groups or to a store. |
| `distributionGroupId` | `destinationGroupIds` | `string` | — | — | No. Shown when `destinationType` = `groups` | Group IDs to release to, separated by commas or semicolons. Empty means the default group. |
| `destinationStoreId` | — | `string` | — | — | Yes. Shown when `destinationType` = `store` | ID of the store to release to. |
| `isSilent` | — | `boolean` | — | — | No. Shown when `destinationType` = `groups` | Do not email testers about the release. It can still be installed. |

The `symbolsPath` and `nativeLibrariesPath` conditions name `AndroidNative` and `Windows`, which are not allowed values of `symbolsOption`. They are cloned from the source as they are.

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find `appFile`. A missing file fails the task.
3. Upload the binary to the app named by `appSlug`. For a `.zip` or `.msi` build, record `buildVersion`.
4. Upload the symbols that `symbolsOption` selects, when their paths are set.
5. Attach the release notes from `releaseNotesInput` or `releaseNotesFile`.
6. Release to the groups in `distributionGroupId`, or to the store in `destinationStoreId`. `isMandatory` and `isSilent` set how testers are told.
7. A failed upload or release fails the task.

## Examples

Release an Android build to a tester group, with its mapping file:

```yaml
steps:
  - task: MobileAppDistribute@1
    inputs:
      serverEndpoint: mobile-distribution
      appSlug: contoso/field-app
      appFile: $(Build.ArtifactStagingDirectory)/app-release.aab
      symbolsOption: Android
      symbolsMappingTxtFile: app/build/outputs/mapping/release/mapping.txt
      releaseNotesOption: input
      releaseNotesInput: Build $(Build.BuildNumber)
      destinationType: groups
      distributionGroupId: 7d2f4c3e-1a2b-4c5d-8e9f-0a1b2c3d4e5f
```

Release an iOS build to a store, with notes from a file:

```yaml
steps:
  - task: MobileAppDistribute@1
    inputs:
      serverEndpoint: mobile-distribution
      appSlug: contoso/field-app-ios
      appFile: $(Build.ArtifactStagingDirectory)/FieldApp.ipa
      symbolsOption: Apple
      symbolsDsymFiles: $(Build.ArtifactStagingDirectory)/**/*.dSYM
      releaseNotesOption: file
      releaseNotesFile: docs/release-notes.txt
      destinationType: store
      destinationStoreId: 2b9c1d4e-5f60-4a7b-8c9d-0e1f2a3b4c5d
```

## Migrating

See [task-map](../migration/task-map.md).
