# RemotePowerShell@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `allowRemoteLoginTasks`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin enables `allowRemoteLoginTasks`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Runs a PowerShell script on a list of remote Windows machines through PowerShell remoting
(WinRM), from one agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents, or agents with `pwsh` that can open WinRM sessions (TBD). The targets accept WinRM. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `allowRemoteLoginTasks` must be on. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `Machines` | — | multiLine | — | — | Yes | Target machines, comma-separated, as `host` or `host:port`. A variable that holds the list also works. |
| `UserName` | — | string | — | — | No | Account used for the remote session, as `domain\user` or `user@domain`. |
| `UserPassword` | — | string | — | — | No | Password of that account. Pass it as a secret variable. |
| `ScriptType` | — | pickList | `Inline` | `FilePath`, `Inline` | No | Run a script `FilePath` that already exists on the target, or `Inline` text. |
| `ScriptPath` | — | filePath | — | — | When `ScriptType` = `FilePath` | Path of the `.ps1` file on the target machine. |
| `InlineScript` | — | multiLine | `# Write your powershell commands here.\n\nWrite-Output "Hello World"` | — | When `ScriptType` = `Inline` | PowerShell code to run on each target. |
| `ScriptArguments` | — | string | — | — | No. Shown when `ScriptType` = `FilePath` | Arguments for the script file. |
| `InitializationScript` | — | filePath | — | — | No. Shown when `ScriptType` = `FilePath` | Path on the target of a script that runs in the session before the main script, for example to load modules. |
| `SessionVariables` | — | string | — | — | No. Shown when `ScriptType` = `FilePath` | PowerShell assignments, such as `$region = 'eu'`, that set variables for both the initialization script and the main script. |
| `CommunicationProtocol` | — | pickList | `Https` | `Http`, `Https` | No | WinRM transport for the session. |
| `AuthenticationMechanism` | — | pickList | `Default` | `Default`, `Credssp` | No | WinRM authentication. `Credssp` lets the remote script use the credentials for a second hop. |
| `NewPsSessionOptionArguments` | — | string | `-SkipCACheck -IdleTimeout 7200000 -OperationTimeout 0 -OutputBufferingMode Block` | — | No | Arguments for `New-PSSessionOption`, such as timeouts and certificate checks. |
| `ErrorActionPreference` | — | pickList | `stop` | `stop`, `continue`, `silentlyContinue` | No | Value of `$ErrorActionPreference` at the top of the script. |
| `failOnStderr` | — | boolean | `false` | — | No | Fail when the script writes to the error stream. |
| `ignoreLASTEXITCODE` | — | boolean | `false` | — | No | Do not fail when `$LASTEXITCODE` is non-zero at the end of the script. |
| `WorkingDirectory` | — | filePath | — | — | No | Folder on the target that the script starts in. |
| `RunPowershellInParallel` | — | boolean | `true` | — | No | Run on all targets at once. Otherwise one target at a time. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline when `allowRemoteLoginTasks` is off.
2. Open a session to each machine in `Machines` with `UserName` and `UserPassword`, over
   `CommunicationProtocol` and `AuthenticationMechanism`, with the options in
   `NewPsSessionOptionArguments`.
3. In each session, set `SessionVariables`, run `InitializationScript`, then run the script
   (`ScriptPath` with `ScriptArguments`, or `InlineScript`) in `WorkingDirectory`.
   `ErrorActionPreference` is set first.
4. Sessions run at the same time with `RunPowershellInParallel: true`, otherwise one after
   another. Each target's output is prefixed with its name in the log (TBD).
5. A target fails on a terminating error, on a non-zero `$LASTEXITCODE` (unless
   `ignoreLASTEXITCODE: true`), or on error-stream output with `failOnStderr: true`. The task
   fails when any target fails.

## Examples

```yaml
steps:
  - task: RemotePowerShell@1
    inputs:
      Machines: app01.example.internal:5986,app02.example.internal:5986
      UserName: EXAMPLE\deploy
      UserPassword: $(DeployPassword)
      ScriptType: Inline
      InlineScript: |
        Restart-Service -Name OrdersWorker
        Get-Service -Name OrdersWorker
      CommunicationProtocol: Https
```

## Migrating

See [task-map](../migration/task-map.md).
