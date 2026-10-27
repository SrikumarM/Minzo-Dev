# CmdScript@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

## Purpose

Runs a Windows `.cmd` or `.bat` file with `cmd.exe`. It can also carry the environment
variables that the file sets over to the later steps of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows. Not supported in Windows containers; use `CommandLine@1` there. |
| Automatic demands | `Cmd`. |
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

1. The agent expands `$(var)` macros in the inputs.
2. The agent runs `cmd.exe /D /E:ON /V:OFF /S /C "CALL "<filename>" <arguments>"` in
   `workingFolder`.
3. With `modifyEnvironment: true`, the agent runs `set` in the same `cmd.exe` session after
   the file ends. It compares the result with the environment it started with, and sets each
   new or changed variable for the later steps of the job.
4. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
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
