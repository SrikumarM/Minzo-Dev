# ShScript@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs a shell script file from the workspace with bash, with the script's own folder as the
default working directory. For new pipelines, `BashScript@1` covers the same ground.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux. Windows with Git Bash or WSL installed. |
| Automatic demands | `sh`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `scriptPath` | — | filePath | — | — | Yes | Script file to run, relative to the repository root. |
| `args` | — | string | — | — | No | Arguments for the script. |
| `disableAutoCwd` | — | boolean | `false` | `true`, `false` | No | Use `cwd` as the working directory instead of the script's folder. |
| `cwd` | — | filePath | — | — | No. Shown when `disableAutoCwd` = `true` | Folder the script runs in. Empty means `$(System.DefaultWorkingDirectory)`. |
| `failOnStandardError` | — | boolean | `false` | `true`, `false` | No | Mark the step failed when anything arrives on stderr. |

## Outputs

None of its own. A script can set output variables with
`##ci[task.setvariable variable=<name>;isOutput=true]<value>`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent picks the working directory:
   - `disableAutoCwd: false`: the folder that holds `scriptPath`.
   - `disableAutoCwd: true`: `cwd`, or `$(System.DefaultWorkingDirectory)` when `cwd` is
     empty.

   A relative `scriptPath` or `cwd` is under `$(System.DefaultWorkingDirectory)`. A missing
   script fails the task.
3. The agent runs `bash <scriptPath> <args>` there, with the same bash as `BashScript@1`.
   `args` is split into words at spaces; quotes group words. The file does not need the
   executable bit. Write it with LF line endings.
4. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
5. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code: Failed.
   - `failOnStandardError: true` and at least one line on stderr: Failed.

## Examples

Run a script in its own folder:

```yaml
steps:
  - checkout: self
  - task: ShScript@1
    inputs:
      scriptPath: ci/smoke-test.sh
      args: --env staging
```

Run it from the repository root instead:

```yaml
steps:
  - task: ShScript@1
    inputs:
      scriptPath: ci/lint.sh
      disableAutoCwd: true
      cwd: $(Build.SourcesDirectory)
      failOnStandardError: true
```

## Migrating

See [task-map](../migration/task-map.md).
