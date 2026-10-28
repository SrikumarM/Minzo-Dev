# PodInstall@1

> Status: implemented after v1, in batch T3-3 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Installs the CocoaPods dependencies of a Swift or Objective-C project by running `pod install`.
It can refresh the local spec repositories first.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS |
| Requirements | CocoaPods, the `pod` command, on the agent's `PATH`. |
| Automatic demands | `pod`. The agent reports the `pod` capability when it finds the command on its `PATH`, so the job goes only to such agents. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder to run `pod` in, relative to `System.DefaultWorkingDirectory`. Empty means the repository folder. |
| `forceRepoUpdate` | — | boolean | `false` | `true`, `false` | No | Run `pod repo update` before the install. |
| `projectDirectory` | — | filePath | — | — | No | Root folder of the Xcode project, passed as `--project-directory`. Empty means the project that the `Podfile` names, or else the single Xcode project CocoaPods finds. |

## Outputs

None.

## Behaviour

1. Change to `workingDirectory`, or to the repository folder when it is empty.
2. With `forceRepoUpdate: true`, run `pod repo update`. Its failure fails the task before the
   install.
3. Run `pod install`. With `projectDirectory` set, pass it as
   `--project-directory=<folder>`.
4. With no `projectDirectory` and no project in the `Podfile`, CocoaPods looks for an Xcode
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
