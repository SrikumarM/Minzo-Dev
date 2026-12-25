# RemotePowerShell@1

> Status: implemented after v1, in batch Gated (ADR 0028). The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Runs a PowerShell script on a list of remote Windows machines through PowerShell remoting
(WinRM), from one agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents only, with Windows PowerShell 5.1 (`powershell.exe`). Other agents fail the task: `pwsh` on Linux or macOS has no dependable WinRM client. The targets accept WinRM. |
| Requirements | The agent can open WinRM sessions to the targets: HTTPS listeners on the targets, or the targets in the agent's `TrustedHosts` for HTTP outside a domain. `Credssp` also needs CredSSP enabled for the client role on the agent and the server role on the targets. The task changes none of these settings. |
| Automatic demands | `Agent.OS -equals Windows`. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `winrmEndpoint` | — | connection:winrm | — | — | No | *Extension.* A `winrm` connection ([../api/rest.md](../api/rest.md#apiconnections)) that gives the one target machine, the account, the authentication, HTTPS or HTTP, and an optional pinned certificate. Not with `Machines`, `UserName`, `UserPassword`, `CommunicationProtocol` or `AuthenticationMechanism`, which it replaces. |
| `Machines` | — | multiLine | — | — | When `winrmEndpoint` is empty | Target machines, comma-separated or one per line, as `host` or `host:port`. A variable that holds the list also works. |
| `UserName` | — | string | — | — | No | Account used for the remote session, as `domain\user` or `user@domain`. Empty means the agent's own account. |
| `UserPassword` | — | string | — | — | No | Password of that account. Pass it as a secret variable, or better, use a `winrm` connection in `winrmEndpoint`, whose password stays sealed in the server. |
| `ScriptType` | — | pickList | `Inline` | `FilePath`, `Inline` | No | Run a script `FilePath` that already exists on the target, or `Inline` text. |
| `ScriptPath` | — | filePath | — | — | When `ScriptType` = `FilePath` | Path of the `.ps1` file on the target machine. |
| `InlineScript` | — | multiLine | `# Write your powershell commands here.\n\nWrite-Output "Hello World"` | — | When `ScriptType` = `Inline` | PowerShell code to run on each target. |
| `ScriptArguments` | — | string | — | — | No. Shown when `ScriptType` = `FilePath` | Arguments for the script file, as PowerShell text. |
| `InitializationScript` | — | filePath | — | — | No. Shown when `ScriptType` = `FilePath` | Path on the target of a script that runs in the session before the main script, for example to load modules. |
| `SessionVariables` | — | string | — | — | No. Shown when `ScriptType` = `FilePath` | PowerShell assignments, such as `$region = 'eu'`, that set variables for both the initialization script and the main script. |
| `CommunicationProtocol` | — | pickList | `Https` | `Http`, `Https` | No | WinRM transport for the session. |
| `AuthenticationMechanism` | — | pickList | `Default` | `Default`, `Credssp` | No | WinRM authentication. `Credssp` lets the remote script use the credentials for a second hop. |
| `NewPsSessionOptionArguments` | — | string | `-IdleTimeout 7200000 -OperationTimeout 0 -OutputBufferingMode Block` | — | No | Arguments for `New-PSSessionOption`, such as timeouts and certificate checks. |
| `ErrorActionPreference` | — | pickList | `stop` | `stop`, `continue`, `silentlyContinue` | No | Value of `$ErrorActionPreference` at the top of the script. |
| `failOnStderr` | — | boolean | `false` | — | No | Fail when the script writes to the error stream. |
| `ignoreLASTEXITCODE` | — | boolean | `false` | — | No | Do not fail when `$LASTEXITCODE` is non-zero at the end of the script. |
| `WorkingDirectory` | — | filePath | — | — | No | Folder on the target that the script starts in. |
| `RunPowershellInParallel` | — | boolean | `true` | — | No | Run on all targets at once. Otherwise one target at a time. |

## Outputs

None.

## Behaviour

1. The compiler rejects the pipeline unless `MZ_ALLOW_REMOTE_LOGIN_TASKS` is `true`, and the
   scheduler checks the setting again when the job starts. On an agent that is not Windows, the
   task fails.
2. The agent writes one Windows PowerShell script into `$(Agent.TempDirectory)` and runs it with
   `powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Unrestricted -File <script>`.
   `UserPassword` reaches that process only as the environment variable `REMOTE_TASK_PASSWORD`;
   the script turns it into a credential with `ConvertTo-SecureString`. The password is never in
   the script file or on a command line, and the masker hides it in the log.
3. The script opens a session to each machine in `Machines` with `New-PSSession`, with that
   credential (or the agent's own account when `UserName` is empty), over
   `CommunicationProtocol` (`-UseSSL` for `Https`; the port of a `host:port` entry, otherwise
   5986 for HTTPS and 5985 for HTTP), with `AuthenticationMechanism` and the options of
   `New-PSSessionOption <NewPsSessionOptionArguments>`. The default validates the target's HTTPS
   certificate; adding options that skip certificate checks (`-SkipCACheck`, `-SkipCNCheck`,
   `-SkipRevocationCheck`) gives the step a warning. All sessions open before any script runs,
   so a machine that cannot be reached fails the task before anything runs anywhere.
4. In each session, through `Invoke-Command`, it sets `ErrorActionPreference`, changes to
   `WorkingDirectory`, then sets `SessionVariables`, dot-sources `InitializationScript` and runs
   `ScriptPath` with `ScriptArguments` (for `FilePath`), or runs `InlineScript` (for `Inline`).
5. With `RunPowershellInParallel: true`, the targets run at the same time; otherwise one after
   another, and the first target that fails stops the task before the next one starts. Each line
   of a target's output, warnings and host output is prefixed with `[<machine>]` in the log; its
   errors go to the error stream with the same prefix.
6. A target fails on a terminating error, on a non-zero `$LASTEXITCODE` at the end (unless
   `ignoreLASTEXITCODE: true`). With `failOnStderr: true`, any error-stream output fails the task.
   The task fails when any target fails, and the log ends with the failed machines' names. The
   sessions are closed at the end.
7. With `winrmEndpoint`, the connection replaces `Machines`, `UserName`, `UserPassword`,
   `CommunicationProtocol` and `AuthenticationMechanism`; a step that sets one of them as well
   fails before anything runs. The target is the connection's host, on the port of its URL, or
   5986 over HTTPS and 5985 over HTTP. The connection's username and password reach PowerShell
   only as `REMOTE_TASK_USER` and `REMOTE_TASK_PASSWORD`, and the session uses its authentication
   (`Negotiate`, `Kerberos` or `Basic`). Without a thumbprint, the session checks the target's
   HTTPS certificate against the CAs the agent trusts. With one, the agent first connects to the
   target over TLS itself and goes on only when the certificate's SHA-1 or SHA-256 thumbprint is
   the pinned one; then, for this step's session only, it turns the session's CA, name and
   revocation checks off, so a self-signed certificate works. A different certificate fails the
   step before any password is sent. The check runs on a connection of its own just before the
   session, because the WinRM client cannot check the session's own connection; that is why a
   pinned connection takes `Negotiate` or `Kerberos` and never `Basic`
   ([../security.md](../security.md#remote-login-tasks)).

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

A machine outside a domain, through a `winrm` connection named `app03` whose URL is
`winrm://app03.example.internal`, with a local account `.\deploy`, `Negotiate` and the thumbprint
of the machine's self-signed certificate:

```yaml
steps:
  - task: RemotePowerShell@1
    inputs:
      winrmEndpoint: app03
      InlineScript: Restart-Service -Name OrdersWorker
```

## Migrating

See [task-map](../migration/task-map.md).
