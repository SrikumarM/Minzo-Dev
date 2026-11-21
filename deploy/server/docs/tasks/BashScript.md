# BashScript@1

> Status: implemented in milestone M8.

> Tier: T1. Implemented in v1.

## Purpose

Runs a bash script, inline or from a file, on Linux agents and on Windows agents that have
bash. It also covers plain `sh` scripts, and it is the task behind the `bash` shorthand.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux. Windows with Git for Windows installed. |
| Automatic demands | `bash`. Since M12 the server adds it to every dispatch of a job with this step that any agent of its pool may claim, so the job goes only to agents that report the `bash` capability. A dispatch pinned to one deployment target gets no added demand. |
| Pool | Agent pools. Not available in `pool: server`. |

On Linux the agent runs `bash` from `PATH`. On Windows it runs the `bash.exe` of Git for
Windows: the `InstallPath` in `HKLM\SOFTWARE\GitForWindows`, then `%ProgramFiles%\Git\bin`, then
the first `bash.exe` on `PATH` outside `System32` and `WindowsApps`. Those two start WSL, which
does not understand Windows paths, so WSL bash is never used. The agent reports the path it found
as the `bash` capability ([../agents.md](../agents.md#concepts)). Without one the step fails with
`bash was not found: install Git for Windows or put bash.exe on PATH`.

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `targetType` | — | pickList | `filePath` | `filePath`, `inline` | No | Choose between a script file and the inline `script` text. |
| `filePath` | — | filePath | — | — | When `targetType` = `filePath` | Script file to run. Absolute, or relative to `$(System.DefaultWorkingDirectory)`. |
| `arguments` | — | string | — | — | No. Shown when `targetType` = `filePath` | Arguments after the file path. Split at white space; a pair of `'` or `"` quotes groups text with spaces into one argument and is removed. There are no escapes and no shell expansion, so Windows paths keep their backslashes. An unclosed quote fails the step. |
| `script` | — | multiLine | `# Write your commands here\n\necho 'Hello world'` | — | When `targetType` = `inline` | Body of the inline script. |
| `workingDirectory` | — | filePath | — | — | No | Folder the script starts in. Empty means `$(Build.SourcesDirectory)`. |
| `failOnStderr` | — | boolean | `false` | `true`, `false` | No | Mark the step failed when anything arrives on stderr. |
| `bashEnvValue` | — | string | — | — | No | Path of a startup file that bash runs before the script, passed as `BASH_ENV`. The value is expanded first. It replaces any `BASH_ENV` already in the environment, for this step only. |
| `noProfile` | — | boolean | `true` | `true`, `false` | No | *Extension.* Pass `--noprofile`, so bash skips the system and user profile files. |
| `noRc` | — | boolean | `true` | `true`, `false` | No | *Extension.* Pass `--norc`, so bash skips `~/.bashrc`. |

## Outputs

None of its own. A script can set output variables with
`##mz[task.setvariable variable=<name>;isOutput=true]<value>`. Later steps in the job read
them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent builds the environment: non-secret variables (upper case, other characters
   replaced by `_`; see [../variables.md](../variables.md#environment-variable-mapping)), the
   step's `env:` map, and `BASH_ENV` when `bashEnvValue` is set. Secrets are present only when
   mapped in `env:`.
3. Inline mode: the agent writes `script` to a file in `$(Agent.TempDirectory)` and runs
   `bash --noprofile --norc -eo pipefail <file>` in `workingDirectory`.
   - `noProfile: false` drops `--noprofile`. `noRc: false` drops `--norc`.
   - `-e` and `-o pipefail` stop the script at the first failing command, including a
     failing command inside a pipeline.
4. File mode: the agent runs `<filePath> <arguments>` in `workingDirectory`. On Linux the
   file needs a shebang line and the executable bit. A file without the executable bit gets a
   warning, and the agent runs it as `bash <filePath> <arguments>` instead. On Windows the agent
   always runs `bash <filePath> <arguments>`, without a warning. `noProfile` and `noRc` apply to
   inline mode only.
5. Output lines go through the `##mz` command parser, then the secret masker, then to the log.
6. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code: Failed.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##mz[task.complete result=...]` command sets the result explicitly.
   - A signal that ends the process: Failed, with the signal's name in the issue.

### Shorthand

The `bash` shorthand compiles to this task with `targetType: inline`. This step:

```yaml
- bash: ./ci/test.sh --fast
  workingDirectory: $(Build.SourcesDirectory)
  failOnStderr: true
```

is the same as:

```yaml
- task: BashScript@1
  inputs:
    targetType: inline
    script: ./ci/test.sh --fast
    workingDirectory: $(Build.SourcesDirectory)
    failOnStderr: true
```

## Examples

Inline script that sets an output variable:

```yaml
steps:
  - bash: |
      echo "##mz[task.setvariable variable=packageName;isOutput=true]orders-api.zip"
    name: meta
    displayName: Record package name
  - bash: echo "Package is $(meta.packageName)"
```

Script file from the template repo, with a startup file and a secret mapped through `env`:

```yaml
steps:
  - checkout: templates
  - task: BashScript@1
    displayName: Deploy container
    inputs:
      targetType: filePath
      filePath: $(Build.SourcesDirectory)/scripts/linux/docker-deploy.sh
      arguments: registry.internal/acme/orders-api:$(Build.BuildNumber)
      bashEnvValue: $(Build.SourcesDirectory)/scripts/linux/env.sh
    env:
      REGISTRY_TOKEN: $(REGISTRY_TOKEN)   # secrets need explicit mapping
```

## Migrating

See [task-map](../migration/task-map.md).
