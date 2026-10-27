# CommandLine@1

> Status: implemented in milestone M8.

> Tier: T1. Implemented in v1.

## Purpose

Runs an inline script with the agent's default command shell: bash on Linux, `cmd.exe` on
Windows. It is the task behind the `script` shorthand.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Shell | Linux: `bash` from `PATH`. Windows: `cmd.exe`. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `script` | — | multiLine | `echo Write your commands here\n\necho Hello world` | — | Yes | Body of the script. |
| `workingDirectory` | — | filePath | — | — | No | Folder the script starts in. Empty means `$(Build.SourcesDirectory)`. |
| `failOnStderr` | — | boolean | `false` | `true`, `false` | No | Mark the step failed when anything arrives on stderr. |

To run a script file, call it from `script`, or use `BashScript@1`, `PowerShellScript@1` or
`CmdScript@1`.

## Outputs

None of its own. A script can set output variables with
`##ci[task.setvariable variable=<name>;isOutput=true]<value>`. Later steps in the job read
them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent writes `script` to a file in `$(Agent.TempDirectory)`. On Windows the file gets
   the `.cmd` extension and CRLF line endings, because `cmd.exe` misreads labels and `goto` in a
   batch file with LF line endings.
3. The agent builds the environment: non-secret variables (upper case, other characters
   replaced by `_`; see [../variables.md](../variables.md#environment-variable-mapping)) plus
   the step's `env:` map. Secrets are present only when mapped in `env:`.
4. The agent starts the shell in `workingDirectory`:
   - Linux: `bash --noprofile --norc -e <file>`. The `-e` flag stops the script at the first
     failing command.
   - Windows: `cmd.exe /D /E:ON /V:OFF /S /C "CALL "<file>.cmd""`, passed as this exact
     command line.
   On Windows, command echo stays on, so the log shows each command with its prompt before its
   output, for example `D:\w\1\s>echo hello`. Start the script with `@echo off` to hide it.
5. On Windows, a batch file started from the script without `call` replaces the script. The
   lines after it never run. Tools such as `npm` are batch files on Windows, so write
   `call npm ci`.
6. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
7. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code: Failed.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.
8. The step keys `timeoutInMinutes`, `retryCountOnTaskFailure` and `continueOnError` apply as
   for every step. `continueOnError: true` turns a failure into SucceededWithIssues.

### Shorthand

The `script` shorthand compiles to this task. This step:

```yaml
- script: echo Hello from $(Agent.OS)
  displayName: Greet
  workingDirectory: $(Build.SourcesDirectory)
  failOnStderr: true
```

is the same as:

```yaml
- task: CommandLine@1
  displayName: Greet
  inputs:
    script: echo Hello from $(Agent.OS)
    workingDirectory: $(Build.SourcesDirectory)
    failOnStderr: true
```

## Examples

Inline script:

```yaml
steps:
  - task: CommandLine@1
    displayName: Show tool versions
    inputs:
      script: |
        echo "Building $(Build.BuildNumber) on $(Agent.Name)"
        git --version
```

npm on a Windows agent, with `call` so that the later lines still run:

```yaml
pool:
  name: windows-builds
steps:
  - checkout: self
  - task: CommandLine@1
    displayName: Install and build
    inputs:
      script: |
        call npm ci
        call npm run build
      workingDirectory: $(Build.SourcesDirectory)\web
```

## Migrating

See [task-map](../migration/task-map.md).
