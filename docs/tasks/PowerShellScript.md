# PowerShellScript@1

> Status: implemented in milestone M8.

> Tier: T1. Implemented in v1.

## Purpose

Runs a PowerShell script, inline or from a file, with Windows PowerShell or with pwsh. It is the
task behind the `powershell` and `pwsh` shorthands. Scripts that need cloud credentials use this
task too, with the credentials from a connection or secret variable mapped through `env`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows and Linux |
| Interpreter | Windows: `powershell.exe` (Windows PowerShell 5.1), or `pwsh` when `pwsh: true`. Other platforms: always `pwsh`. |
| Requirements | `pwsh` must be installed on non-Windows agents, and on Windows agents when `pwsh: true`. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `targetType` | — | pickList | `filePath` | `filePath`, `inline` | No | Choose between a `.ps1` file and the inline `script` text. |
| `filePath` | — | filePath | — | — | When `targetType` = `filePath` | The `.ps1` file to run. Absolute, or relative to `$(System.DefaultWorkingDirectory)`. |
| `arguments` | — | string | — | — | No. Shown when `targetType` = `filePath` | Parameters for the script file, positional or named, for example `-Name web -Port 8080`. Ignored in inline mode. |
| `script` | — | multiLine | `# Write your PowerShell commands here.\n\nWrite-Host "Hello World"` | At most 20000 characters | When `targetType` = `inline` | Body of the inline script. Put longer scripts in a file. |
| `errorActionPreference` | — | pickList | `stop` | `default`, `stop`, `continue`, `silentlyContinue` | No | Written as `$ErrorActionPreference` at the top of the script. |
| `warningPreference` | — | pickList | `default` | `default`, `stop`, `continue`, `silentlyContinue` | No | Written as `$WarningPreference`. `default` writes nothing. |
| `informationPreference` | — | pickList | `default` | `default`, `stop`, `continue`, `silentlyContinue` | No | Written as `$InformationPreference`. `default` writes nothing. |
| `verbosePreference` | — | pickList | `default` | `default`, `stop`, `continue`, `silentlyContinue` | No | Written as `$VerbosePreference`. `default` writes nothing. |
| `debugPreference` | — | pickList | `default` | `default`, `stop`, `continue`, `silentlyContinue` | No | Written as `$DebugPreference`. `default` writes nothing. |
| `progressPreference` | — | pickList | `silentlyContinue` | `default`, `stop`, `continue`, `silentlyContinue` | No | Written as `$ProgressPreference`. `default` writes nothing. |
| `failOnStderr` | — | boolean | `false` | `true`, `false` | No | Mark the step failed when the error stream or stderr receives anything. When `false`, only the exit code decides. |
| `showWarnings` | — | boolean | `false` | `true`, `false` | No | Report script warnings as warning issues on the step. The agent turns each output line that starts with `WARNING: ` into a warning, so a script that prints such a line itself also counts, and a warning of several lines gives only its first. |
| `ignoreLASTEXITCODE` | — | boolean | `false` | `true`, `false` | No | Skip the final `$LASTEXITCODE` check. |
| `pwsh` | — | boolean | `false` | `true`, `false` | No | On Windows, run `pwsh` from `PATH` instead of `powershell.exe`. |
| `workingDirectory` | — | filePath | — | — | No | Folder the script starts in. Empty means `$(Build.SourcesDirectory)`. |
| `runScriptInSeparateScope` | — | boolean | `false` | `true`, `false` | No | Start the script with the call operator `&` instead of dot-sourcing it, so it gets its own scope and does not change global variables. |

## Outputs

None of its own. A script can set output variables with
`Write-Host "##ci[task.setvariable variable=<name>;isOutput=true]<value>"`. Later steps in
the job read them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent writes a wrapper file `<tmp>.ps1` in `$(Agent.TempDirectory)`, UTF-8 with a byte
   order mark, so Windows PowerShell 5.1 does not read it in the ANSI code page:
   - First, each preference that is not `default`, for example
     `$ErrorActionPreference='Stop'`. The values ignore case; any other value fails the step.
   - Then the inline script, or `. '<filePath>' <arguments>`.
3. The agent builds the environment: non-secret variables (upper case, other characters
   replaced by `_`; see [../variables.md](../variables.md#environment-variable-mapping)) plus
   the step's `env:` map. Secrets are present only when mapped in `env:`.
4. The agent runs, in `workingDirectory`:

   ```text
   powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Unrestricted -Command "$ErrorActionPreference='Stop'; . '<tmp>.ps1'; if (Test-Path -LiteralPath variable:\LASTEXITCODE) { exit $LASTEXITCODE }"
   ```

   `pwsh` replaces `powershell.exe` when `pwsh: true` or on a non-Windows agent. With
   `runScriptInSeparateScope: true` the wrapper is called with `&` instead of `.`. With
   `ignoreLASTEXITCODE: true` the `$LASTEXITCODE` check is left out. The check sits in
   `-Command`, not in the wrapper, because an `exit N` inside a dot-sourced file reaches the
   process as exit code 1.
5. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
   PowerShell can cut long error lines. A secret cut in the middle may then escape the masker,
   so keep secrets out of command lines that can end up in an error message.
6. The step result:
   - A terminating error fails the step. With the default `errorActionPreference: stop`,
     every error is terminating.
   - A non-zero exit code fails the step.
   - The `$LASTEXITCODE` check fails the step, unless `ignoreLASTEXITCODE: true`.
   - `failOnStderr: true` and at least one line on stderr or the error stream: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.
   - Otherwise the step succeeds.

### Shorthand

The `powershell` and `pwsh` shorthands compile to this task with `targetType: inline`.

```yaml
- powershell: Get-Service W3SVC
  errorActionPreference: continue
```

is the same as:

```yaml
- task: PowerShellScript@1
  inputs:
    targetType: inline
    script: Get-Service W3SVC
    errorActionPreference: continue
```

And:

```yaml
- pwsh: ./build.ps1 -Configuration Release
```

is the same as:

```yaml
- task: PowerShellScript@1
  inputs:
    pwsh: true
    targetType: inline
    script: ./build.ps1 -Configuration Release
```

`powershell` uses Windows PowerShell 5.1 on Windows and pwsh elsewhere. `pwsh` always uses
pwsh.

## Examples

Script file from the template repo, in a deployment hook:

```yaml
steps:
  - checkout: templates
    path: templates
  - task: PowerShellScript@1
    displayName: Deploy via repo script
    inputs:
      targetType: filePath
      filePath: $(Pipeline.Workspace)/templates/scripts/windows/iis-standard-deploy.ps1
      arguments: >-
        -AppName 'MyProdDotNetApp'
        -PackagePath '$(Pipeline.Workspace)/drop/MyProdDotNetApp.zip'
        -BackupRoot 'D:\ci-backups'
```

Native tool whose exit code should not fail the step:

```yaml
steps:
  - task: PowerShellScript@1
    inputs:
      targetType: inline
      script: |
        robocopy .\out D:\sites\reports /MIR
        if ($LASTEXITCODE -ge 8) { throw "robocopy failed with $LASTEXITCODE" }
      ignoreLASTEXITCODE: true
```

## Migrating

See [task-map](../migration/task-map.md).
