# ApkSign@1

> Status: implemented after v1, in batch T3-5 (ADR 0028).

> Tier: T3. Implemented after the v1 core.

## Purpose

Signs Android APK files with `apksigner` and aligns them with `zipalign`. The keystore comes
from the secure file library and is removed from the agent when the step ends. The file's pipeline
permissions and checks apply ([environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)).

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A JDK and the Android SDK build tools (`apksigner`, `zipalign`). |
| Automatic demands | `java`, the capability an agent reports when `java` is on its `PATH`. |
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
| `apksignerFile` | `apksignerLocation` | string | — | — | No. Shown when `apksign` = `true`. | Path of an `apksigner` to use instead of the one from the SDK (relative to `System.DefaultWorkingDirectory`). |
| `zipalign` | — | boolean | `true` | `true`, `false` | No | Align the APK files with `zipalign`. |
| `zipalignVersion` | — | string | `latest` | — | No. Shown when `zipalign` = `true`. | Build-tools version that provides `zipalign`. `latest` picks the newest one installed. |
| `zipalignFile` | `zipalignLocation` | string | — | — | No. Shown when `zipalign` = `true`. | Path of a `zipalign` to use instead of the one from the SDK (relative to `System.DefaultWorkingDirectory`). |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task matches `apkFiles` under `Build.SourcesDirectory`, with the patterns of
   [`FileCopy@1`](FileCopy.md); an absolute pattern is matched from its own folder. No match fails
   the task.
3. It finds each tool it needs before it changes anything: the file `zipalignFile` or
   `apksignerFile` names, when set; otherwise the `build-tools/<version>` folder of the Android
   SDK in `ANDROID_HOME`, or `ANDROID_SDK_ROOT` when that is unset, where `latest` is the newest
   release folder (a preview such as `36.0.0-rc1` is not picked); otherwise the tool on the
   step's `PATH`, when neither variable is set. A tool that is not found fails the task.
4. With `zipalign: true`, it aligns each APK first with `zipalign <page> -f 4 <apk>
   <apk>.aligned` and then replaces the APK with the aligned file. `<page>` aligns uncompressed
   native libraries to memory pages: `-P 16` (16 KB pages) when `zipalign` comes from
   build-tools 35 or later, and `-p` (4 KB pages) from an older release, or from `zipalignFile`
   or the `PATH`, where the release is unknown and `-p` works with every release. Alignment comes before signing, because
   `apksigner` signatures do not survive a later alignment.
5. With `apksign: true`, it fetches the keystore into a file of its own in
   `$(Agent.TempDirectory)`, readable by the agent user only, and signs each APK with
   `apksigner sign --ks <keystore> --ks-pass env:APKSIGN_KS_PASS [--ks-key-alias <alias>]
   [--key-pass env:APKSIGN_KEY_PASS] <apksignerArguments> <apk>`. The passwords reach
   `apksigner` through those two environment variables of its process, never on its command
   line, and the masker hides them in the log. Without `apksignerKeyPassword`, `apksigner` uses
   the keystore password for the key. The server gives the keystore to the job only because this
   step names it.
6. It deletes the keystore file when the step ends, also when a step above fails; the job end
   empties `Agent.TempDirectory` should the agent stop first.
7. A tool that exits with a non-zero code fails the task at that APK. The signature is not
   verified separately; add `apksigner verify` in a script step when a pipeline needs it.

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
