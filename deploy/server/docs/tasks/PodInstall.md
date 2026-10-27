# PodInstall@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

## Purpose

Installs the CocoaPods dependencies of a Swift or Objective-C project by running `pod install`.
It can refresh the local spec repositories first.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS |
| Automatic demands | None. The agent must have the `pod` command on `PATH`. Whether the task adds a `pod` demand: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder to run `pod` in. Empty means the repository folder. |
| `forceRepoUpdate` | — | boolean | `false` | `true`, `false` | No | Run `pod repo update` before the install. |
| `projectDirectory` | — | filePath | — | — | No | Root folder of the Xcode project. Empty means the project that the `Podfile` names, or else the single Xcode project the task finds. |

## Outputs

None.

## Behaviour

1. Change to `workingDirectory`, or to the repository folder when it is empty.
2. With `forceRepoUpdate: true`, run `pod repo update`.
3. Run `pod install`. With `projectDirectory` set, pass it as the project folder.
4. With no `projectDirectory` and no project in the `Podfile`, the task looks for an Xcode
   project. It fails when it finds more than one.
5. A non-zero exit code from `pod` fails the task.

## Examples

```yaml
steps:
  - task: PodInstall@1
    inputs:
      workingDirectory: ios
      forceRepoUpdate: true
```

## Migrating

See [task-map](../migration/task-map.md).
