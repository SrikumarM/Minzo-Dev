# CMakeBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Runs `cmake` with the arguments you give, in a build folder that the task creates when it does
not exist. Use one step to configure and another to build.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | CMake on the agent's `PATH`, plus the compilers and generators the project uses. |
| Automatic demands | `cmake` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `workingDirectory` | `cwd` | filePath | `build` | — | No | Folder `cmake` runs in. A relative path is relative to the repository root. The folder is created when it does not exist. |
| `cmakeArgs` | — | string | — | — | No | Arguments for `cmake`, for example `..` or `--build . --config Release`. |
| `runInsideShell` | — | boolean | `false` | `true`, `false` | No | Run `cmake` through the platform's shell, so environment variables inside `cmakeArgs` are expanded. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task creates `workingDirectory` when it does not exist.
3. It runs `cmake <cmakeArgs>` there, directly or through the shell when
   `runInsideShell: true`.
4. A missing `cmake`, or a non-zero exit code, fails the task.

## Examples

Configure, then build a release:

```yaml
steps:
  - task: CMakeBuild@1
    displayName: Configure
    inputs:
      workingDirectory: build
      cmakeArgs: .. -DCMAKE_BUILD_TYPE=Release
  - task: CMakeBuild@1
    displayName: Build
    inputs:
      workingDirectory: build
      cmakeArgs: --build . --config Release --parallel
```

## Migrating

See [task-map](../migration/task-map.md).
