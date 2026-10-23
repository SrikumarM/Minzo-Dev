# ApkSign@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Signs Android APK files with `apksigner` and aligns them with `zipalign`. The keystore comes
from the secure file library and is removed from the agent when the step ends.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A JDK and the Android SDK build tools (`apksigner`, `zipalign`). |
| Automatic demands | `JDK` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `apkFiles` | `files` | filePath | `**/*.apk` | — | Yes | APK files to process, as a path or glob pattern relative to the repository root. |
| `apksign` | — | boolean | `true` | `true`, `false` | No | Sign the APK files. |
| `apksignerKeystoreFile` | `keystoreFile` | secureFile | — | — | When `apksign` = `true` | Keystore in the secure file library. It is downloaded for the step and deleted afterwards. |
| `apksignerKeystorePassword` | `keystorePass` | string | — | — | No. Shown when `apksign` = `true`. | Password of the keystore. Pass it from a secret variable. |
| `apksignerKeystoreAlias` | `keystoreAlias` | string | — | — | No. Shown when `apksign` = `true`. | Alias of the signing key in the keystore. |
| `apksignerKeyPassword` | `keyPass` | string | — | — | No. Shown when `apksign` = `true`. | Password of the key. Pass it from a secret variable. |
| `apksignerVersion` | — | string | `latest` | — | No. Shown when `apksign` = `true`. | Build-tools version that provides `apksigner`. `latest` picks the newest one installed. |
| `apksignerArguments` | — | string | `--verbose` | — | No. Shown when `apksign` = `true`. | Extra arguments for `apksigner`. |
| `apksignerFile` | `apksignerLocation` | string | — | — | No. Shown when `apksign` = `true`. | Full path of an `apksigner` to use instead of the one from the SDK. |
| `zipalign` | — | boolean | `true` | `true`, `false` | No | Align the APK files with `zipalign`. |
| `zipalignVersion` | — | string | `latest` | — | No. Shown when `zipalign` = `true`. | Build-tools version that provides `zipalign`. `latest` picks the newest one installed. |
| `zipalignFile` | `zipalignLocation` | string | — | — | No. Shown when `zipalign` = `true`. | Full path of a `zipalign` to use instead of the one from the SDK. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task matches `apkFiles`. No match fails the task.
3. With `zipalign: true`, it aligns each APK first. Alignment comes before signing, because
   `apksigner` signatures do not survive a later alignment.
4. With `apksign: true`, it downloads the keystore and signs each APK with `apksigner sign`.
5. It deletes the downloaded keystore, also when a step above fails.
6. A tool that is missing, or that exits with a non-zero code, fails the task.

## Examples

Align and sign the release APK:

```yaml
steps:
  - task: ApkSign@1
    inputs:
      apkFiles: app/build/outputs/apk/release/*.apk
      apksignerKeystoreFile: release.keystore
      apksignerKeystorePassword: $(KEYSTORE_PASSWORD)
      apksignerKeystoreAlias: release
      apksignerKeyPassword: $(KEY_PASSWORD)
```

## Migrating

See [task-map](../migration/task-map.md).
