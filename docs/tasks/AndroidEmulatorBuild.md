# AndroidEmulatorBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness only. It is not planned. Use `GradleBuild@1` instead, and start an
> emulator from a `script` step when tests need one.

## Purpose

Runs a Gradle build of an Android project, and can create, start and stop an Android Virtual
Device (AVD) around it.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | The Android SDK, with `ANDROID_HOME` set. |
| Automatic demands | `AndroidSDK` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gradleWrapper` | — | filePath | — | — | No | Path of the Gradle wrapper script. When it is empty, `gradle` from the `PATH` is used. |
| `gradleProj` | — | filePath | — | — | No | Project folder, where the root `build.gradle` lives. |
| `gradleArguments` | — | string | `build` | — | No | Arguments and tasks passed to Gradle. |
| `avdName` | — | string | `AndroidBuildEmulator` | — | Yes | Name of the AVD to create or start. |
| `createAvd` | — | boolean | `false` | `true`, `false` | No | Create the AVD named in `avdName`. The source lists `AndroidBuildEmulator` as this boolean's default; the platform reads it as `false`. |
| `emulatorTarget` | — | string | `android-19` | — | When `createAvd` = `true` | SDK target for the new AVD, for example `android-19`. |
| `emulatorDevice` | — | string | `Nexus 5` | — | No. Shown when `createAvd` = `true`. | Device profile for the new AVD. |
| `avdAbi` | — | string | `default/armeabi-v7a` | — | When `createAvd` = `true` | ABI of the system image for the new AVD. |
| `avdForce` | — | boolean | `false` | `true`, `false` | No. Shown when `createAvd` = `true`. | Replace an AVD that already has this name. |
| `avdOptionalArgs` | — | string | — | — | No. Shown when `createAvd` = `true`. | Extra arguments for `android create avd`. |
| `startEmulator` | — | boolean | `false` | `true`, `false` | No | Start the emulator before the build and stop it afterwards. |
| `emulatorTimeout` | — | string | `300` | — | When `startEmulator` = `true` | Seconds to wait for the emulator to boot. |
| `emulatorHeadless` | — | boolean | `false` | `true`, `false` | No. Shown when `startEmulator` = `true`. | Start the emulator without a display. |
| `emulatorOptionalArgs` | — | string | `-no-snapshot-load -no-snapshot-save` | — | No. Shown when `startEmulator` = `true`. | Extra arguments for the `emulator` command. |
| `deleteAvd` | — | boolean | `false` | `true`, `false` | No. Shown when `startEmulator` = `true`. | Delete the AVD when the step ends. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. With `createAvd: true`, the task creates the AVD. An AVD with the same name fails the task
   unless `avdForce: true`.
3. With `startEmulator: true`, it starts the emulator and waits for it to boot. A boot that
   takes longer than `emulatorTimeout` seconds fails the task.
4. It runs Gradle in `gradleProj` with `gradleArguments`. A non-zero exit code fails the task.
5. It stops the emulator, and deletes the AVD when `deleteAvd: true`.

## Examples

Build and run instrumented tests on a headless emulator:

```yaml
steps:
  - task: AndroidEmulatorBuild@1
    inputs:
      gradleWrapper: gradlew
      gradleProj: app
      gradleArguments: connectedAndroidTest
      avdName: ci-emulator
      createAvd: true
      emulatorTarget: android-30
      avdAbi: default/x86_64
      startEmulator: true
      emulatorHeadless: true
      deleteAvd: true
```

## Migrating

See [task-map](../migration/task-map.md).
