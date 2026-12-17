# CloudCli@1

> Status: implemented. Needs a cloud connection (AWS, Azure or OCI).

> Tier: Cloud.

## Purpose

Signs the provider's CLI in with a cloud connection, then runs a script that uses it: `bash` or
`pwsh` on Linux, and Windows PowerShell, `pwsh` or a batch file on Windows. The script runs through
a shell, so it may pipe, loop and call the CLI several times. For a single command with an argument
list and no shell, use `CloudCommand@1`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | The provider's CLI on the agent's `PATH`: `aws`, `az` or `oci`. The shell for `scriptType`: `bash`, `pwsh`, Windows PowerShell or `cmd`. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | — | connection:cloud | — | — | Yes | A cloud connection of the project. Its provider decides which CLI is signed in: `aws`, `az` or `oci`. |
| `region` | — | string | — | — | No | Region for the session. Overrides the connection's default region. |
| `scriptType` | — | pickList | — | `bash`, `pscore`, `ps`, `batch` | Yes | Shell: `bash`, `pscore` (pwsh), `ps` (Windows PowerShell) or `batch` (cmd). Linux agents support `bash` and `pscore`. |
| `scriptLocation` | — | pickList | `scriptPath` | `inlineScript`, `scriptPath` | Yes | Run a script file or an inline script. |
| `scriptPath` | — | filePath | — | — | Shown when `scriptLocation` = `scriptPath` | Path to the script, relative to `$(System.DefaultWorkingDirectory)`. |
| `inlineScript` | — | multiLine | — | — | Shown when `scriptLocation` = `inlineScript` | Script text. |
| `arguments` | `scriptArguments` | string | — | — | No | Arguments passed to the script. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder the script runs in, relative to `$(System.DefaultWorkingDirectory)`. Defaults to the repository root. |
| `failOnStandardError` | — | boolean | `false` | `true`, `false` | No | Fail the step when the script writes anything to standard error. |
| `useGlobalConfig` | — | boolean | `false` | `true`, `false` | No | Reuse the agent's own CLI configuration instead of a private one for this step. The step then does not sign in; the agent's existing session is used. |
| `exposeCredentials` | — | boolean | `false` | `true`, `false` | No | Also give the script the connection's credentials as environment variables, for a script that authenticates an SDK itself. Not a security boundary: the script runs as the same account and can read the sign-in either way. Refused for an AWS connection with a role: the variables would carry the connection's own keys, not the role's. |
| `visibleCliLogin` | — | boolean | `true` | `true`, `false` | No | Show the sign-in command's output in the log. |
| `keepCliSessionActive` | — | boolean | `false` | `true`, `false` | No | Reserved. Sign in again while the script runs, so a long script does not hit token expiry. No effect with the current credential sign-in. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. It reads `cloudConnection`, picks the CLI from the connection's provider, and fails the step,
   naming the CLI, when it is not on the step's `PATH`.
3. It signs the CLI in with the connection, into a private configuration directory under
   `$(Agent.TempDirectory)` as `CloudCommand@1` does — AWS and OCI through `0600` credentials and
   config files, Azure through `az login` — unless `useGlobalConfig` is `true`, when it reuses the
   agent's own CLI configuration and signs in nothing. With `exposeCredentials` the credentials are
   also set as environment variables for the script. The secret is masked in the log; `az login`
   takes it as an argument, so on Azure it is visible in the host's process list while `az` runs.
4. It runs the script with `scriptType`, in `workingDirectory`, with `arguments`. An inline `pscore`
   or `ps` script does not get `arguments`.
5. A non-zero exit code fails the step; so does any standard-error output when
   `failOnStandardError` is `true`.
6. The private configuration directory is removed when the step ends, whether it passed or failed.

## Examples

Run an inline bash script against an AWS connection:

```yaml
steps:
  - task: CloudCli@1
    displayName: List the buckets
    inputs:
      cloudConnection: prod-aws
      scriptType: bash
      scriptLocation: inlineScript
      inlineScript: |
        set -e
        aws s3 ls | sort
```

Run a pwsh script file with arguments against an Azure connection:

```yaml
steps:
  - task: CloudCli@1
    displayName: Rotate the keys
    inputs:
      cloudConnection: prod-azure
      scriptType: pscore
      scriptLocation: scriptPath
      scriptPath: scripts/rotate-keys.ps1
      arguments: -Environment prod
      workingDirectory: $(Build.SourcesDirectory)
```

## Migrating

See [task-map](../migration/task-map.md).
