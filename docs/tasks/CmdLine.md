# CmdLine@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Runs an inline script or a script file with the agent's default command shell: bash on Linux,
`cmd.exe` on Windows. It also covers batch files, and it is the task behind the `script`
shorthand.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Shell | Linux: `bash`. Windows: `cmd.exe`. |
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

In the tables on this page, `—` in the Default column means the input has no default. `—` in
the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `script` | multiLine | — | — | When `filePath` is not set | Inline script body. |
| `filePath` | filePath | — | — | When `script` is not set | Path to the script file to run. |
| `arguments` | string | TBD | — | No | Arguments passed to the script file. Whether they apply to inline scripts: TBD. |
| `workingDirectory` | filePath | `$(Build.SourcesDirectory)` | — | No | Directory the script runs in. |
| `failOnStderr` | boolean | `false` | `true`, `false` | No | Fail the step when the script writes anything to stderr. |

Behaviour when both `script` and `filePath` are set: TBD.

## Outputs

None of its own. A script can set output variables with
`##ci[task.setvariable variable=<name>;isOutput=true]<value>`. Later steps in the job read
them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. Inline mode: the agent writes `script` to a temporary file. On Windows the file gets the
   `.cmd` extension.
3. The agent builds the environment: non-secret variables (upper case, `.` replaced by `_`)
   plus the step's `env:` map. Secrets are present only when mapped in `env:`.
4. The agent starts the shell in `workingDirectory`:
   - Linux: `bash --noprofile --norc -e <file>`. The `-e` flag stops the script at the first
     failing command.
   - Windows: `cmd.exe /D /E:ON /V:OFF /S /C "CALL "<file>.cmd""`.
   - File mode runs `filePath` with `arguments`. The exact command line per platform is TBD.
5. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
6. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code: Failed.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.
7. The step keys `timeoutInMinutes`, `retryCountOnTaskFailure` and `continueOnError` apply as
   for every step. `continueOnError: true` turns a failure into SucceededWithIssues.

## Examples

Inline script:

```yaml
steps:
  - task: CmdLine@1
    displayName: Show tool versions
    inputs:
      script: |
        echo "Building $(Build.BuildNumber) on $(Agent.Name)"
        git --version
```

Script file from the repo, with arguments:

```yaml
steps:
  - checkout: self
  - task: CmdLine@1
    displayName: Run build script
    inputs:
      filePath: build/ci-build.sh
      arguments: --configuration Release
      workingDirectory: $(Build.SourcesDirectory)/src
      failOnStderr: true
```

Batch file on a Windows agent:

```yaml
pool:
  name: windows-builds
steps:
  - checkout: self
  - task: CmdLine@1
    displayName: Package with batch script
    inputs:
      filePath: tools\package.cmd
      arguments: $(Build.BuildId)
```

## Shorthand

The `script` shorthand compiles to this task. This step:

```yaml
- script: echo Hello from $(Agent.OS)
  displayName: Greet
  workingDirectory: $(Build.SourcesDirectory)
  failOnStderr: true
```

is the same as:

```yaml
- task: CmdLine@1
  displayName: Greet
  inputs:
    script: echo Hello from $(Agent.OS)
    workingDirectory: $(Build.SourcesDirectory)
    failOnStderr: true
```

## Migrating

See [docs/migration/README.md](../migration/README.md).
