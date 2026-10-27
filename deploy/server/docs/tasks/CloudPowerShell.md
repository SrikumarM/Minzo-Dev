# CloudPowerShell@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Signs the cloud provider's PowerShell module in with a cloud connection, then runs a PowerShell script, from a file or inline, in that session.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The provider's PowerShell module on the agent, and `pwsh` on Linux. Exact demand: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection the session signs in with. |
| `ScriptType` | — | `pickList` | `FilePath` | `FilePath`, `InlineScript` | No | Run a script file or an inline script. |
| `ScriptPath` | — | `filePath` | — | — | No. Shown when `ScriptType` = `FilePath` | Path to the `.ps1` file, absolute or relative to the working directory. |
| `Inline` | — | `multiLine` | `# You can write your cloud powershell scripts inline here. \n# You can also pass predefined and custom variables to this script using arguments` | — | No. Shown when `ScriptType` = `InlineScript` | Script text. Up to 5000 characters; use a file for a longer script. |
| `ScriptArguments` | — | `string` | — | — | No. Shown when `ScriptType` = `FilePath` | Arguments for a script file. Not used for inline scripts. |
| `errorActionPreference` | — | `pickList` | `stop` | `stop`, `continue`, `silentlyContinue` | No | Value of `$ErrorActionPreference` for the script. |
| `FailOnStandardError` | — | `boolean` | `false` | — | No | Fail when the script writes to the error stream or to stderr. |
| `cloudPowerShellVersion` | `TargetCloudPs` | `pickList` | `OtherVersion` | `LatestVersion`, `OtherVersion` | No | Load the newest installed version of the provider's module, or a version you name. |
| `preferredCloudPowerShellVersion` | `CustomTargetCloudPs` | `string` | — | — | Yes. Shown when `cloudPowerShellVersion` = `OtherVersion` | Module version to load, as an exact version such as `1.2.3`. Wildcards are not allowed. |
| `pwsh` | — | `boolean` | `false` | — | No | On Windows, run with `pwsh` instead of Windows PowerShell. |
| `validateScriptSignature` | — | `boolean` | `false` | — | No. Shown when `ScriptType` = `FilePath` | Check that the script file is signed and valid before it runs. |
| `workingDirectory` | — | `filePath` | — | — | No | Folder the script runs in. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Load the provider's module at `cloudPowerShellVersion`, and sign in with the connection.
3. With `validateScriptSignature: true`, check the script signature. An invalid signature fails the task.
4. Run the script in `workingDirectory`, with `errorActionPreference` set, using `pwsh` or Windows PowerShell.
5. A non-zero exit or a terminating error fails the task. With `FailOnStandardError`, so does error output.
6. Sign out and clear the session context, whether the script passed or failed.

## Examples

Run an inline script with pwsh:

```yaml
steps:
  - task: CloudPowerShell@1
    inputs:
      cloudConnection: prod-cloud
      ScriptType: InlineScript
      Inline: |
        ./scripts/Get-Usage.ps1 -ResourceGroup rg-web-prod
      cloudPowerShellVersion: LatestVersion
      pwsh: true
```

Run a script file with a pinned module version:

```yaml
steps:
  - task: CloudPowerShell@1
    inputs:
      cloudConnection: prod-cloud
      ScriptType: FilePath
      ScriptPath: scripts/Set-Tags.ps1
      ScriptArguments: -Environment prod
      cloudPowerShellVersion: OtherVersion
      preferredCloudPowerShellVersion: 12.1.0
```

## Migrating

See [task-map](../migration/task-map.md).
