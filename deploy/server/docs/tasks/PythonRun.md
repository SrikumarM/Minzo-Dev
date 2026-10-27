# PythonRun@1

> Status: implemented in milestone M8.

> Tier: T1. Implemented in v1.

## Purpose

Runs a Python script, inline or from a file, with a Python interpreter on the agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A Python interpreter on the agent, as `python` on `PATH` or set in `pythonInterpreter`. There is no `python3` fallback: on Debian and Ubuntu without `python-is-python3`, set `pythonInterpreter`. The tier-2 task `InstallPython@1` will put a chosen version on `PATH`. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `scriptSource` | — | pickList | `filePath` | `filePath`, `inline` | Yes | Choose between a `.py` file in the workspace and the inline `script` text. |
| `scriptPath` | — | filePath | — | — | When `scriptSource` = `filePath` | The `.py` file to run. Absolute, or relative to `$(System.DefaultWorkingDirectory)`. |
| `script` | — | multiLine | — | — | When `scriptSource` = `inline` | Body of the inline script. |
| `arguments` | — | string | — | — | No | Command-line arguments. The script reads them from `sys.argv`. Split at white space; a pair of `'` or `"` quotes groups text with spaces into one argument and is removed. There are no escapes and no shell expansion. An unclosed quote fails the step. |
| `pythonInterpreter` | — | string | — | — | No | Path of the interpreter file. Empty means the `python` found on `PATH`. |
| `workingDirectory` | — | filePath | — | — | No | Folder the script starts in. Empty means `$(System.DefaultWorkingDirectory)`. |
| `failOnStderr` | — | boolean | `false` | `true`, `false` | No | Mark the step failed when anything arrives on stderr. |

## Outputs

None of its own. A script can set output variables by printing
`##ci[task.setvariable variable=<name>;isOutput=true]<value>`. Later steps in the job read
them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. Inline mode: the agent writes `script` to a `.py` file in `$(Agent.TempDirectory)`.
3. The agent builds the environment: non-secret variables (upper case, other characters
   replaced by `_`; see [../variables.md](../variables.md#environment-variable-mapping)) plus
   the step's `env:` map. Secrets are present only when mapped in `env:`.
4. The agent picks the interpreter: `pythonInterpreter` when set, otherwise `python` on
   `PATH`.
5. The agent runs `<interpreter> <file> <arguments>` in `workingDirectory`.
6. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
7. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code, including an uncaught exception: Failed.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.
   - No interpreter found: Failed, with the issue `No interpreter found: …`.

## Examples

Inline script that sets an output:

```yaml
steps:
  - task: PythonRun@1
    name: ver
    displayName: Compute version
    inputs:
      scriptSource: inline
      script: |
        import os
        build_id = os.environ["BUILD_BUILDID"]
        print(f"##ci[task.setvariable variable=semver;isOutput=true]1.4.{build_id}")
  - script: echo Version $(ver.semver)
```

Script file with arguments and a chosen interpreter:

```yaml
steps:
  - checkout: self
  - task: PythonRun@1
    displayName: Validate config files
    inputs:
      scriptSource: filePath
      scriptPath: tools/validate_config.py
      arguments: --strict config/
      pythonInterpreter: /opt/python3.12/bin/python3
      failOnStderr: true
```

## Migrating

See [task-map](../migration/task-map.md).
