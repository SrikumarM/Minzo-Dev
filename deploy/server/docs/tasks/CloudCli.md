# CloudCli@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Signs the cloud provider's CLI in with a cloud connection, then runs a script that uses it: bash or pwsh on Linux, and PowerShell, pwsh or a batch file on Windows.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The provider's CLI on the agent, as the adapter names it. Exact demand: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectionType` | — | `pickList` | `cloudRM` | `cloudRM`, `ciServer` | Yes | Sign in with a cloud connection (`cloudRM`), or with the CI server's own workload identity connection (`ciServer`). |
| `cloudConnection` | — | `connection:cloud` | — | — | Yes. Shown when `connectionType` = `cloudRM` | Cloud connection the CLI signs in with. |
| `ciServerConnection` | — | `connection:generic` | — | — | Yes. Shown when `connectionType` = `ciServer` | CI server connection whose workload identity the CLI signs in with. |
| `scriptType` | — | `pickList` | — | `ps`, `pscore`, `batch`, `bash` | Yes | Shell: `ps` (Windows PowerShell), `pscore` (pwsh), `batch` (cmd) or `bash`. Linux agents support `bash` and `pscore`. |
| `scriptLocation` | — | `pickList` | `scriptPath` | `inlineScript`, `scriptPath` | Yes | Run a script file or an inline script. |
| `scriptPath` | — | `filePath` | — | — | Yes. Shown when `scriptLocation` = `scriptPath` | Path to the script: `.ps1`, `.bat`, `.cmd` or `.sh`. |
| `inlineScript` | — | `multiLine` | — | — | Yes. Shown when `scriptLocation` = `inlineScript` | Script text. |
| `arguments` | `scriptArguments` | `string` | — | — | No | Arguments passed to the script. |
| `powerShellErrorActionPreference` | — | `pickList` | `stop` | `stop`, `continue`, `silentlyContinue` | No. Shown when `scriptType` = `ps` or `scriptType` = `pscore` | Value of `$ErrorActionPreference` set at the top of a PowerShell script. |
| `addSpnToEnvironment` | — | `boolean` | `false` | — | No | Give the script the connection's client ID, secret or federated token, and tenant ID, as environment variables. |
| `useGlobalConfig` | — | `boolean` | `false` | — | No | Use the agent's shared CLI configuration folder, not a private one for this step. |
| `workingDirectory` | `cwd` | `filePath` | — | — | No | Folder the script runs in. Defaults to `$(System.DefaultWorkingDirectory)`. |
| `failOnStandardError` | — | `boolean` | `false` | — | No | Fail the step when anything is written to stderr. |
| `powerShellIgnoreLASTEXITCODE` | — | `boolean` | `false` | — | No. Shown when `scriptType` = `ps` or `scriptType` = `pscore` | Do not end a PowerShell script with its last exit code. |
| `visibleCliLogin` | — | `boolean` | `true` | — | No | Show the CLI sign-in output in the log. |
| `allowNoSubscriptions` | — | `boolean` | `false` | — | No | Allow an identity that can see no subscriptions, and do not select one. |
| `keepCliSessionActive` | — | `boolean` | `false` | — | No | Experimental. Sign in again while the script runs, so long scripts do not hit token expiry. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Give the step a private CLI configuration folder, unless `useGlobalConfig` is `true`.
3. Sign the CLI in with the connection: a secret, a certificate or a federated token, as the connection holds. With `allowNoSubscriptions: false`, select the connection's subscription.
4. Run the script with `scriptType`, in `workingDirectory`, with `arguments`. With `addSpnToEnvironment`, add the credential variables to its environment.
5. A non-zero exit code fails the step. With `failOnStandardError`, so does any stderr output.
6. Sign out and delete the private configuration folder, whether the script passed or failed.

## Examples

Run an inline bash script:

```yaml
steps:
  - task: CloudCli@1
    inputs:
      cloudConnection: prod-cloud
      scriptType: bash
      scriptLocation: inlineScript
      inlineScript: |
        set -e
        ./scripts/print-resources.sh rg-web-prod
```

Run a pwsh script file with arguments:

```yaml
steps:
  - task: CloudCli@1
    inputs:
      connectionType: cloudRM
      cloudConnection: prod-cloud
      scriptType: pscore
      scriptLocation: scriptPath
      scriptPath: scripts/rotate-keys.ps1
      arguments: -Environment prod
      workingDirectory: $(Build.SourcesDirectory)
```

## Migrating

See [task-map](../migration/task-map.md).
