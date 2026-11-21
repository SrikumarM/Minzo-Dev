# CmdScript@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs a Windows `.cmd` or `.bat` file with `cmd.exe`. It can also carry the environment
variables that the file sets over to the later steps of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows. Not supported in Windows containers; use `CommandLine@1` there. |
| Automatic demands | `Cmd`, which the agent reports on Windows as the path of `cmd.exe`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `filename` | — | filePath | — | A `.cmd` or `.bat` file | Yes | Batch file to run. Absolute, or relative to the default working directory, which can differ from `workingFolder`. |
| `arguments` | — | string | — | — | No | Arguments for the batch file. |
| `modifyEnvironment` | — | boolean | `False` | `true`, `false` | No | Carry environment variables that the file sets or changes over to the later steps of the job. |
| `workingFolder` | — | filePath | — | — | No | Folder the file runs in. Empty means the folder that holds the file. |
| `failOnStandardError` | — | boolean | `false` | `true`, `false` | No | Mark the step failed when anything arrives on stderr. |

## Outputs

None. With `modifyEnvironment: true`, changed environment variables become job variables for
the later steps.

## Behaviour

1. The agent expands `$(var)` macros in the inputs. A relative `filename` or `workingFolder`
   is under `$(System.DefaultWorkingDirectory)`. A missing file fails the task.
2. The agent runs `cmd.exe /D /E:ON /V:OFF /S /C "CALL "<filename>" <arguments>"` in
   `workingFolder`. `arguments` is passed to `cmd.exe` as written, so `cmd.exe` quoting
   applies. On a Linux or macOS agent the task fails.
3. With `modifyEnvironment: true`, the same `cmd.exe` session runs `SET` into a temporary file
   after the file ends with exit code `0`. The agent compares the result with the environment
   the step started with, and sets each new or changed variable, `PATH` included, in the
   environment of the later steps of the job. It logs the name of each variable it sets, not
   the value. Variables that the file removed stay set. A value with a character outside ASCII
   is skipped with a warning, because `SET` writes in the console code page
   ([TD-163](../tech-debt.md#register)).
4. Output lines go through the `##mz` command parser, then the secret masker, then to the log.
5. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code: Failed.
   - `failOnStandardError: true` and at least one line on stderr: Failed.

## Examples

Run a batch file from the repo:

```yaml
pool:
  name: windows-builds
steps:
  - checkout: self
  - task: CmdScript@1
    inputs:
      filename: tools\package.cmd
      arguments: $(Build.BuildId)
```

Set up a build environment once and keep it for the next steps:

```yaml
steps:
  - task: CmdScript@1
    displayName: Load toolchain environment
    inputs:
      filename: C:\toolchains\v17\setenv.bat
      arguments: x64
      modifyEnvironment: true
  - script: cl /?
```

## Migrating

See [task-map](../migration/task-map.md).
