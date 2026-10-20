# Python@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Runs a Python script, inline or from a file, with a Python interpreter on the agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A Python interpreter on the agent. The tier-2 task `UsePython@1` will install versions on demand. |
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `scriptSource` | pickList | TBD | `filePath`, `inline` | No | Run a file or an inline script. |
| `scriptPath` | filePath | — | — | When `scriptSource: filePath` | Path to the `.py` file. |
| `script` | multiLine | — | — | When `scriptSource: inline` | Inline script body. |
| `arguments` | string | TBD | — | No | Arguments passed to the script. The script reads them from `sys.argv`. |
| `pythonInterpreter` | filePath | TBD | — | No | Path to the interpreter to use. How the task finds an interpreter when this is empty: TBD. |
| `workingDirectory` | filePath | TBD | — | No | Directory the script runs in. |
| `failOnStderr` | boolean | TBD | `true`, `false` | No | Fail the step when the script writes anything to stderr. |

## Outputs

None of its own. A script can set output variables by printing
`##ci[task.setvariable variable=<name>;isOutput=true]<value>`. Later steps in the job read
them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. Inline mode: the agent writes `script` to a temporary `.py` file.
3. The agent builds the environment: non-secret variables (upper case, `.` replaced by `_`)
   plus the step's `env:` map. Secrets are present only when mapped in `env:`.
4. The agent runs `<interpreter> <file> <arguments>` in `workingDirectory`.
5. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
6. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code, including an uncaught exception: Failed.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.
   - No interpreter found: Failed.

## Examples

Inline script that writes a version file and sets an output:

```yaml
steps:
  - task: Python@1
    name: ver
    displayName: Compute version
    inputs:
      scriptSource: inline
      script: |
        import os
        build_id = os.environ["BUILD_BUILDID"]
        version = f"1.4.{build_id}"
        print(f"##ci[task.setvariable variable=semver;isOutput=true]{version}")
  - script: echo Version $(ver.semver)
```

Script file with arguments:

```yaml
steps:
  - checkout: self
  - task: Python@1
    displayName: Validate config files
    inputs:
      scriptSource: filePath
      scriptPath: tools/validate_config.py
      arguments: --strict config/
      workingDirectory: $(Build.SourcesDirectory)
      failOnStderr: true
```

A specific interpreter on a Windows agent:

```yaml
pool:
  name: windows-builds
steps:
  - task: Python@1
    inputs:
      scriptSource: filePath
      scriptPath: scripts\report.py
      pythonInterpreter: C:\Python312\python.exe
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
