# RemoteTestAgentDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Instead, install a platform agent on each test machine, add the
> machines to an environment, and run `InstallTestPlatform@1` and `TestPlatformRun@1` in a
> deployment job there.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.

## Purpose

Installs and configures a test agent on remote Windows machines over WinRM, so that
`RemoteTestAgentRun@1` can run tests on them.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows agent. Windows target machines with WinRM enabled. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `testMachines` | — | string | — | — | Yes | Target machines: a comma-separated list of host names or IP addresses with optional ports, or an output variable such as `$(machineList)`. Without a port, the port of `winRmProtocol` applies. With `Https`, each name must match the certificate CN. |
| `adminUserName` | — | string | — | — | Yes | Administrator account on the target machines. |
| `adminPassword` | — | string | — | — | Yes | Password of that account. Pass it from a secret variable, such as `$(adminPassword)`. |
| `winRmProtocol` | — | pickList | `Http` | `Http`, `Https` | Yes | Protocol of the WinRM connection. |
| `testCertificate` | — | boolean | `true` | `true`, `false` | No. Shown when `winRmProtocol` = `Https`. | Skip the check that a trusted authority issued the machine certificate. |
| `machineUserName` | — | string | — | — | Yes | Account that the test agent runs as. |
| `machinePassword` | — | string | — | — | Yes | Password of that account. Pass it from a secret variable. |
| `runAsProcess` | — | boolean | `false` | `true`, `false` | No | Run the test agent as an interactive process, which UI tests need. |
| `isDataCollectionOnly` | — | boolean | `false` | `true`, `false` | No | Use the agent only to collect data, not to run tests, for example on the machines of the application under test. |
| `testPlatform` | — | pickList | `14.0` | `15.0`, `14.0` | No | Major version of the test agent to install. Match the version the tests were built with. |
| `agentLocation` | — | filePath | — | A local or network path | No | Installer of the test agent. Empty means the task downloads it. From where: TBD. |
| `updateTestAgent` | — | boolean | `false` | `true`, `false` | No | When a test agent is already on a machine, install an update for its version if one exists. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline unless an admin sets
   `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`.
2. Open a WinRM session to each machine in `testMachines`, with `adminUserName` and
   `adminPassword`, over `winRmProtocol`.
3. Copy the test agent installer from `agentLocation`, or download the `testPlatform`
   version, and install it.
4. With `updateTestAgent: true`, update an agent that is already there.
5. Configure the agent to run as `machineUserName`, as an interactive process when
   `runAsProcess: true`, and for data collection only when `isDataCollectionOnly: true`.
6. The task fails when any machine cannot be reached or configured. The secret masker hides
   both passwords in the log.

## Examples

```yaml
steps:
  - task: RemoteTestAgentDeploy@1
    inputs:
      testMachines: test01.example.internal,test02.example.internal
      adminUserName: $(testAdminUser)
      adminPassword: $(testAdminPassword)
      winRmProtocol: Https
      machineUserName: $(testRunUser)
      machinePassword: $(testRunPassword)
      testPlatform: '15.0'
```

## Migrating

See [task-map](../migration/task-map.md).
