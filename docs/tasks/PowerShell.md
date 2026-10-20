# PowerShell@1

> Status: design specification (Phase A). Not implemented yet.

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
| Automatic demands | TBD |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `targetType` | pickList | TBD | `filePath`, `inline` | No | Run a file or an inline script. |
| `filePath` | filePath | — | — | When `targetType: filePath` | Path to the `.ps1` file. |
| `arguments` | string | TBD | — | No | Arguments passed to the script file. |
| `script` | multiLine | — | At most 20000 characters | When `targetType: inline` | Inline script body. |
| `errorActionPreference` | pickList | `stop` | `default` or a PowerShell preference value (full list TBD) | No | Value set as `$ErrorActionPreference` before the script. |
| `warningPreference` | pickList | `default` | as above | No | Value set as `$WarningPreference`. `default` leaves PowerShell's own value. |
| `informationPreference` | pickList | `default` | as above | No | Value set as `$InformationPreference`. |
| `verbosePreference` | pickList | `default` | as above | No | Value set as `$VerbosePreference`. |
| `debugPreference` | pickList | `default` | as above | No | Value set as `$DebugPreference`. |
| `progressPreference` | pickList | `silentlyContinue` | as above | No | Value set as `$ProgressPreference`. |
| `failOnStderr` | boolean | `false` | `true`, `false` | No | Fail the step when anything is written to stderr. |
| `showWarnings` | boolean | `false` | `true`, `false` | No | Report script warnings as warning issues on the run. |
| `ignoreLASTEXITCODE` | boolean | `false` | `true`, `false` | No | Skip the final `$LASTEXITCODE` check. |
| `pwsh` | boolean | `false` | `true`, `false` | No | Use `pwsh` instead of Windows PowerShell on Windows. |
| `runScriptInSeparateScope` | boolean | `false` | `true`, `false` | No | Run the script in a child scope instead of dot-sourcing it. |
| `workingDirectory` | filePath | TBD | — | No | Directory the script runs in. |

## Outputs

None of its own. A script can set output variables with
`Write-Host "##ci[task.setvariable variable=<name>;isOutput=true]<value>"`. Later steps in
the job read them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent writes a wrapper file `<tmp>.ps1`:
   - First, `$ErrorActionPreference='<errorActionPreference>'`, plus each other preference
     that is not `default`.
   - Then the inline script, or a call to `filePath` with `arguments`.
   - Last, a `$LASTEXITCODE` check, unless `ignoreLASTEXITCODE: true`. The check fails the
     step when the last native command exited with a non-zero code.
3. The agent builds the environment: non-secret variables (upper case, `.` replaced by `_`)
   plus the step's `env:` map. Secrets are present only when mapped in `env:`.
4. The agent runs, in `workingDirectory`:

   ```text
   powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Unrestricted -Command ". '<tmp>.ps1'"
   ```

   `pwsh` replaces `powershell.exe` when `pwsh: true` or on a non-Windows agent. With
   `runScriptInSeparateScope: true` the script runs in a child scope. The exact command for
   that case is TBD.
5. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
6. The step result:
   - A terminating error fails the step. With the default `errorActionPreference: stop`,
     every error is terminating.
   - A non-zero exit code fails the step.
   - The `$LASTEXITCODE` check fails the step, unless `ignoreLASTEXITCODE: true`.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.
   - Otherwise the step succeeds.

## Examples

Script file from the template repo, in a deployment hook:

```yaml
steps:
  - checkout: templates
    path: templates
  - task: PowerShell@1
    displayName: Deploy via repo script
    inputs:
      targetType: filePath
      filePath: $(Pipeline.Workspace)/templates/scripts/windows/iis-standard-deploy.ps1
      arguments: >-
        -AppName 'MyProdDotNetApp'
        -PackagePath '$(Pipeline.Workspace)/drop/MyProdDotNetApp.zip'
        -BackupRoot 'D:\ci-backups'
```

Inline pwsh on a Linux agent, with a token from a secret variable:

```yaml
steps:
  - task: PowerShell@1
    displayName: Rotate cache keys
    inputs:
      pwsh: true
      targetType: inline
      script: |
        $headers = @{ Authorization = "Bearer $env:API_TOKEN" }
        Invoke-RestMethod -Method Post -Uri 'https://cache.internal/rotate' -Headers $headers
    env:
      API_TOKEN: $(CacheApiToken)   # secrets need explicit mapping
```

Native tool whose exit code should not fail the step:

```yaml
steps:
  - task: PowerShell@1
    inputs:
      targetType: inline
      script: |
        robocopy .\out D:\sites\reports /MIR
        if ($LASTEXITCODE -ge 8) { throw "robocopy failed with $LASTEXITCODE" }
      ignoreLASTEXITCODE: true
```

## Shorthand

The `powershell` and `pwsh` shorthands compile to this task with `targetType: inline`.

```yaml
- powershell: Get-Service W3SVC
  errorActionPreference: continue
```

is the same as:

```yaml
- task: PowerShell@1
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
- task: PowerShell@1
  inputs:
    pwsh: true
    targetType: inline
    script: ./build.ps1 -Configuration Release
```

`powershell` uses Windows PowerShell 5.1 on Windows and pwsh elsewhere. `pwsh` always uses
pwsh.

## Migrating

See [docs/migration/README.md](../migration/README.md).
