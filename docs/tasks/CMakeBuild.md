# CMakeBuild@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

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
2. The task creates `workingDirectory` when it does not exist. A relative path is under
   `$(System.DefaultWorkingDirectory)`, the repository root of a job with one checkout.
3. It runs `cmake <cmakeArgs>` there, with `cmake` from the step's `PATH`:
   - `runInsideShell: false`: `cmakeArgs` is split into words at spaces; quotes group words.
   - `runInsideShell: true`: `cmakeArgs` goes as written to `sh -c` on Linux and macOS, and to
     `cmd.exe /D /S /C` on Windows, so the shell expands `$VAR` or `%VAR%`.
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
