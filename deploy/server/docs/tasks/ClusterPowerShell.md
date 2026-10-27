# ClusterPowerShell@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Runs a PowerShell script in a session that is already connected to a cluster on a cloud cluster
service. The script can then call the cluster's own cmdlets without logging in itself.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agents. The cluster service's SDK must be installed on the agent. |
| Automatic demands | `Agent.OS -equals Windows`. A demand for the SDK: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `clusterConnection` | `serviceConnectionName` | connection:cloud | — | A `cloud` connection to a cluster | Yes | Cluster the session connects to before the script runs. |
| `ScriptType` | — | pickList | `FilePath` | `FilePath` (script file), `InlineScript` (inline script) | Yes | Whether the script is a file or is written in the task. |
| `ScriptPath` | — | filePath | — | A path. Wildcards and macros allowed. | No. Shown when `ScriptType` = `FilePath` | Script file to run. The pattern must match one file. |
| `Inline` | — | multiLine | `# You can write your PowerShell scripts inline here. \n# You can also pass predefined and custom variables to this script using arguments` | — | No. Shown when `ScriptType` = `InlineScript` | PowerShell commands to run. The default is two comment lines and does nothing. |
| `ScriptArguments` | — | string | — | — | No | Arguments passed to the script, by position or by name. |

## Outputs

None.

## Behaviour

1. The agent starts Windows PowerShell.
2. The provider adapter of `clusterConnection` opens the cluster connection in that session.
3. The agent runs `ScriptPath` with `ScriptArguments`, or the `Inline` commands.
4. The task fails when the connection fails, the script path matches no file or several files,
   or the script ends with an error. Error-action and exit-code rules: the same as
   [`PowerShellScript@1`](PowerShellScript.md) (TBD).

## Examples

Run a script file from the artifact against the cluster:

```yaml
steps:
  - task: ClusterPowerShell@1
    inputs:
      clusterConnection: prod-cluster
      ScriptPath: $(Pipeline.Workspace)/drop/scripts/upgrade-app.ps1
      ScriptArguments: -Version $(Build.BuildNumber)
```

Run inline commands:

```yaml
steps:
  - task: ClusterPowerShell@1
    inputs:
      serviceConnectionName: prod-cluster
      ScriptType: InlineScript
      Inline: |
        Write-Host "Connected. Listing applications."
        Get-Command -Noun *Application* | Select-Object -First 5
```

## Migrating

See [task-map](../migration/task-map.md).
