# Plugin SDK

> Status: not in v1. **Planned post-v1** (deferred 2026-10-21, see [roadmap](roadmap.md#post-v1-deferred-2026-10-21)). Not implemented.

This document explains how to add your own task to the platform. It covers the `task.yaml` manifest, the execution handlers, the environment a task process receives, the Node and PowerShell SDKs, bundle import and versioning.

Related: [tasks/README.md](tasks/README.md) (built-in catalogue), [logging-commands.md](logging-commands.md), [agents.md](agents.md), [api/agent-protocol.md](api/agent-protocol.md#get-tasksidversionzip-post-v1), [examples/plugins/webhook-notify](../examples/plugins/webhook-notify/).

Built-in tasks use the same manifest format with `execution.native: {}` (ADR 0007, see [adr/](adr/)). The SDK has no dependency on any other CI product's task runtime.

## Contents

- [Bundle layout](#bundle-layout)
- [task.yaml reference](#taskyaml-reference)
- [Input types](#input-types)
- [Execution handlers](#execution-handlers)
- [Environment contract](#environment-contract)
- [Node SDK](#node-sdk)
- [PowerShell SDK](#powershell-sdk)
- [Importing a bundle](#importing-a-bundle)
- [Agent cache](#agent-cache)
- [Versioning](#versioning)
- [Example: webhook-notify](#example-webhook-notify)
- [Open items](#open-items)

## Bundle layout

A bundle is a folder (or a zip of it) with `task.yaml` at the root and the files its handler runs:

```
webhook-notify/
├── task.yaml
└── index.js            # what execution.node.target points to
```

## task.yaml reference

The manifest of [examples/plugins/webhook-notify/task.yaml](../examples/plugins/webhook-notify/task.yaml):

```yaml
id: 7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11     # stable UUID across versions
name: WebhookNotify
version: 1.0.0                               # referenced as WebhookNotify@1
friendlyName: Webhook notify
description: Post a JSON message to an incoming-webhook URL held in a generic connection.
category: Utility
minimumAgentVersion: 1.0.0
demands: []
inputs:
  - name: webhook
    type: connection:generic                 # resolved to CI_CONNECTION_WEBHOOK_* env vars
    label: Webhook connection
    required: true
  - name: message
    type: multiLine
    label: Message text
    required: true
  - name: severity
    type: pickList
    label: Severity
    options:
      info: Info
      warning: Warning
      error: Error
    default: info
outputs:
  - name: statusCode
execution:
  node:
    target: index.js                         # runs on the agent's bundled node24
```

Other handlers are declared the same way:

```yaml
execution:
  pwsh: { target: main.ps1 }
  # process: { target: bin/notify, platforms: [linux-x64, windows-x64] }
```

Top-level fields:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `id` | UUID | yes | Identity of the task. Keep it the same across all versions |
| `name` | string | yes | Name used in YAML: `task: WebhookNotify@1` |
| `version` | `major.minor.patch` | yes | The major is what YAML references (`@1`) |
| `friendlyName` | string | yes | Name shown in the UI |
| `description` | string | yes | One line, shown in the UI |
| `category` | string | yes | Catalogue group. The built-in catalogue uses `Build`, `Deploy`, `Package`, `Test`, `Tool`, `Utility` |
| `minimumAgentVersion` | version | no | Oldest agent that can run the task |
| `demands` | string[] | no | Demands added to the job, for example `[ node ]`. Same syntax as `pool.demands` |
| `inputs` | list | no | Input definitions, see below |
| `outputs` | list | no | Output variables the task sets. Each item has `name` |
| `execution` | map | yes | Handler definitions, see [Execution handlers](#execution-handlers) |

Input fields:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `name` | string | yes | Input name. Built-in tasks keep the source catalogue's casing; plugins may use any casing. YAML matches it case-insensitively |
| `type` | string | yes | One of the [input types](#input-types) |
| `label` | string | no | Label shown in the UI (used by the example) |
| `required` | bool | no | Compilation fails if a required input is missing |
| `default` | any | no | Applied when the input is not set |
| `options` | map | `pickList` only | Allowed values and their labels (`value: Label`) |

Outputs are set at runtime with `setVariable(name, value, {output: true})`. Later jobs read them through `dependencies.<job>.outputs['<step>.<name>']`. See [expressions.md](expressions.md).

## Input types

| Type | Value in YAML | Reaches the task as |
|---|---|---|
| `string` | Single line | `INPUT_<NAME>` |
| `multiLine` | Multi-line string | `INPUT_<NAME>`, newlines kept |
| `boolean` | `true` / `false` | `INPUT_<NAME>`; read with `getBoolInput` |
| `pickList` | One key of `options` | `INPUT_<NAME>` |
| `filePath` | Path, relative to the sources directory or absolute | `INPUT_<NAME>`; read with `getPathInput` |
| `int` | Integer | `INPUT_<NAME>` |
| `secureFile` | Name of a secure file in the library | `INPUT_<NAME>` |
| `connection:<kind>` | Name of a service connection of that kind | `INPUT_<NAME>` plus `CI_CONNECTION_<INPUTNAME>_*` |

Connection kinds:

| Kind | Used for |
|---|---|
| `github`, `gitlab`, `ms-git-repos`, `generic-git` | Git hosts. A task input typed `connection:git` accepts `github`, `gitlab` and `ms-git-repos`; `generic-git` has no host API. |
| `registry` | Container registries |
| `package-feed` | npm, NuGet, Maven, Gradle, pip, twine and cargo feeds |
| `kubernetes` | A kubeconfig or cluster token |
| `ssh` | A machine reached over SSH: a username with a private key or a password, and optional `known_hosts` lines. Remote-login tasks only (Gated tier, `CI_ALLOW_REMOTE_LOGIN_TASKS`) |
| `winrm` | Not built: the WinRM tasks of the Gated tier take their user name and password as step inputs |
| `cloud` | Cloud-provider tasks. A provider adapter decides the service (backlog) |
| `code-quality` | A code-quality server |
| `external-ci` | Another CI server whose jobs or artifacts a task uses |
| `generic` | URL plus credentials for anything else (webhooks, REST) |

## Execution handlers

| Handler | Manifest | How the agent runs it |
|---|---|---|
| `node` | `node: { target: index.js }` | `node24 <target>`, with the node24 runtime from the agent's externals |
| `pwsh` | `pwsh: { target: main.ps1 }` | The target script with PowerShell 7 (`pwsh`) |
| `powershell` | `powershell: { target: main.ps1 }` | The target script with Windows PowerShell 5.1 |
| `process` | `process: { target: bin/notify, platforms: [linux-x64, windows-x64] }` | The target binary. `platforms` lists where it can run |
| `native` | `native: {}` | Built into the agent. Built-in tasks only |

- `target` is relative to the bundle root (`CI_TASK_DIR`).
- The process's working directory and environment follow the [environment contract](#environment-contract).
- Results, variables and issues reach the agent only through `##ci[...]` logging commands on stdout. The SDKs write them for you. See [logging-commands.md](logging-commands.md).
- Output is masked like any other step output.

## Environment contract

| Variable | Contents |
|---|---|
| `INPUT_<NAME>` | Input value (name uppercased, spaces to `_`), with defaults applied |
| `CI_VAR_<NAME>` | Each non-secret variable |
| `CI_SECRET_<NAME>` | Each secret the task can read. The SDK deletes these from the environment on load |
| `CI_CONNECTION_<INPUTNAME>_URL` | URL of the connection selected in a `connection:<kind>` input |
| `CI_CONNECTION_<INPUTNAME>_SCHEME` | Its auth scheme |
| `CI_CONNECTION_<INPUTNAME>_AUTH_<KEY>` | Each auth value (for example a token) |
| `CI_CONNECTION_<INPUTNAME>_DATA_<KEY>` | Each non-secret data value |
| `CI_TASK_DIR` | Bundle folder on the agent |
| `CI_WORKSPACE` | `$(Pipeline.Workspace)` |
| `CI_TEMP` | Agent temp folder for this job |
| `CI_SERVER_URI` | Server URL |
| `CI_ACCESS_TOKEN` | Job access token |
| `CI_AGENT_VERSION` | Agent version |

Example for the webhook-notify step below:

```
INPUT_WEBHOOK=release-chat
INPUT_MESSAGE=orders-api 20261020.3 deployed to production
INPUT_SEVERITY=info
CI_CONNECTION_WEBHOOK_URL=https://chat.example.internal/hooks/release
CI_VAR_BUILD_BUILDNUMBER=20261020.3
CI_TASK_DIR=/var/lib/ci-agent/_tasks/WebhookNotify_7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/1.0.0
CI_AGENT_VERSION=1.0.0
```

## Node SDK

Package: `@ci/task-sdk` (name pending open item O1). Source: `sdk/node`, under 300 lines.

```ts
getInput(name: string, required?: boolean): string | undefined
getBoolInput(name: string, required?: boolean): boolean
getPathInput(name: string, required?: boolean): string | undefined
getVariable(name: string): string | undefined
setVariable(name: string, value: string, opts?: { secret?: boolean; output?: boolean }): void
setSecret(value: string): void
getConnection(input: string): { url: string; scheme: string;
                                auth: Record<string, string>; data: Record<string, string> }
logIssue(type: 'error' | 'warning', message: string,
         opts?: { sourcePath?: string; lineNumber?: number; columnNumber?: number; code?: string }): void
setResult(result: 'Succeeded' | 'SucceededWithIssues' | 'Failed', message?: string): void
which(tool: string, required?: boolean): string | undefined
```

| Function | Reads or writes |
|---|---|
| `getInput` | `INPUT_<NAME>`. With `required: true`, a missing value fails the task |
| `getBoolInput` | `INPUT_<NAME>` parsed as a boolean |
| `getPathInput` | `INPUT_<NAME>` as a path |
| `getVariable` | `CI_VAR_<NAME>`, or a secret captured from `CI_SECRET_<NAME>` at load |
| `setVariable` | Writes `##ci[task.setvariable variable=<name>;isSecret=…;isOutput=…]<value>` |
| `setSecret` | Writes `##ci[task.setsecret]<value>`; the value is masked from then on |
| `getConnection` | `CI_CONNECTION_<INPUT>_URL`, `_SCHEME`, `_AUTH_*`, `_DATA_*` |
| `logIssue` | Writes `##ci[task.logissue type=…;sourcepath=…;linenumber=…;columnnumber=…;code=…]<message>` |
| `setResult` | Writes `##ci[task.complete result=…]<message>` |
| `which` | Searches `PATH`. With `required: true`, a missing tool fails the task |

Example:

```js
const sdk = require('@ci/task-sdk');

const folder = sdk.getPathInput('folder', true);
const strict = sdk.getBoolInput('strict');
const zip = sdk.which('zip', true);

sdk.setVariable('reportPath', `${folder}/report.txt`, { output: true });
if (strict && !require('fs').existsSync(folder)) {
  sdk.logIssue('error', `folder not found: ${folder}`, { code: 'E_NOFOLDER' });
  sdk.setResult('Failed', 'missing folder');
} else {
  sdk.setResult('Succeeded');
}
```

## PowerShell SDK

Module: `TaskSdk`, source `sdk/powershell`, under 300 lines. It has the same surface as the Node SDK. The command names below are proposed.

| Node | PowerShell (proposed) |
|---|---|
| `getInput(name, required)` | `Get-TaskInput -Name <name> [-Required]` |
| `getBoolInput(name, required)` | `Get-TaskBoolInput -Name <name> [-Required]` |
| `getPathInput(name, required)` | `Get-TaskPathInput -Name <name> [-Required]` |
| `getVariable(name)` | `Get-TaskVariable -Name <name>` |
| `setVariable(name, value, {secret, output})` | `Set-TaskVariable -Name <name> -Value <value> [-Secret] [-Output]` |
| `setSecret(value)` | `Set-TaskSecret -Value <value>` |
| `getConnection(input)` | `Get-TaskConnection -Input <name>` (returns `Url`, `Scheme`, `Auth`, `Data`) |
| `logIssue(type, message, opts)` | `Write-TaskIssue -Type <error-or-warning> -Message <m> [-SourcePath] [-LineNumber] [-ColumnNumber] [-Code]` |
| `setResult(result, message)` | `Set-TaskResult -Result <Succeeded, SucceededWithIssues or Failed> [-Message <m>]` |
| `which(tool, required)` | `Find-TaskTool -Name <tool> [-Required]` |

Example (`main.ps1`, handler `pwsh`):

```powershell
Import-Module (Join-Path $env:CI_TASK_DIR 'ps_modules/TaskSdk')

$site = Get-TaskInput -Name siteName -Required
$conn = Get-TaskConnection -Input monitor
try {
    Invoke-RestMethod -Method Post -Uri "$($conn.Url)/silence" -Body (@{ site = $site } | ConvertTo-Json)
    Set-TaskVariable -Name silenced -Value 'true' -Output
    Set-TaskResult -Result Succeeded
} catch {
    Write-TaskIssue -Type error -Message $_.Exception.Message
    Set-TaskResult -Result Failed -Message 'could not silence alerts'
}
```

## Importing a bundle

```bash
ci-server task import ./examples/plugins/webhook-notify    # a folder
ci-server task import ./webhook-notify-1.0.0.zip           # or a zip
```

The command:

1. validates `task.yaml`
2. stores the bundle zip in object storage
3. inserts a `tasks` row (id, name, version, manifest, bundle key)

Importing needs the `tasks.import` permission when done through the API (Admin). The task then appears in **Tasks** in the UI and in `GET /api/tasks`.

## Agent cache

When a plan references a plugin task, the agent downloads the bundle once:

```
GET /api/agent/v1/tasks/<id>/<version>.zip
```

It unpacks it to:

```
_work/_tasks/<name>_<id>/<version>/
```

Later jobs that use the same version reuse the folder. Native tasks have no bundle.

## Versioning

- YAML references a **major** version: `task: WebhookNotify@1`.
- At compile time the server resolves `Name@Major` to the **highest imported `Major.x.y`**, and pins it in the plan. With `1.0.0` and `1.2.0` imported, `@1` pins `1.2.0`, and the JobMessage carries `"version": "1.2.0"`.
- Importing `1.3.0` later changes new runs only. Queued and running runs keep `1.2.0`. A redeploy copies the source plan, so it also keeps `1.2.0`. Keep old bundles available.
- A breaking change needs a new major (`2.0.0`). Pipelines opt in by writing `@2`.
- Keep `id` the same across versions.
- All built-in tasks start at `@1`.

## Example: webhook-notify

[examples/plugins/webhook-notify/task.yaml](../examples/plugins/webhook-notify/task.yaml) is the manifest shown in the [reference](#taskyaml-reference) above. [index.js](../examples/plugins/webhook-notify/index.js):

```js
const sdk = require('@ci/task-sdk');

async function main() {
  const conn = sdk.getConnection('webhook');          // { url, scheme, auth, data }
  const text = sdk.getInput('message', true);
  const severity = sdk.getInput('severity') || 'info';

  const res = await fetch(conn.url, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({
      text,
      severity,
      build: sdk.getVariable('Build.BuildNumber'),
      pipeline: sdk.getVariable('Build.DefinitionName'),
    }),
  });

  sdk.setVariable('statusCode', String(res.status), { output: true });
  if (!res.ok) {
    sdk.setResult('Failed', `webhook returned HTTP ${res.status}`);
    return;
  }
  sdk.setResult('Succeeded', 'notification sent');
}

main().catch((err) => sdk.setResult('Failed', err.message));
```

It uses the global `fetch` of node24, and sets the declared output `statusCode`.

Import it:

```bash
ci-server task import ./examples/plugins/webhook-notify
```

Create a `generic` service connection named `release-chat` whose URL is the incoming-webhook URL. Then use the task, for example in a deployment's `on.success` hook:

```yaml
on:
  success:
    steps:
      - task: WebhookNotify@1
        name: notify
        displayName: Tell the release channel
        inputs:
          webhook: release-chat
          message: $(Build.DefinitionName) $(Build.BuildNumber) deployed to $(Environment.Name)
          severity: info
      - script: echo "webhook answered $(notify.statusCode)"
```

## Open items

- **TBD:** handler choice when a manifest lists several handlers (for example `node` and `process`).
- **TBD:** how `process` targets are named per platform (for example a `.exe` suffix on Windows).
- **TBD:** how a bundle gets the SDK package that `index.js` requires (vendored `node_modules` in the bundle, or provided by the agent), and whether bundles must ship all other dependencies.
- **TBD:** validation rules of `task import` beyond the manifest schema (for example that handler targets exist), and whether importing an existing (id, version) is refused.
- **TBD:** what happens when an agent is older than `minimumAgentVersion`.
- **TBD:** normalisation of `CI_VAR_<NAME>` (assumed: uppercase, `.` to `_`).
- **TBD:** values of `CI_CONNECTION_<INPUTNAME>_SCHEME`.
- **TBD:** result when a task process exits non-zero without `setResult`, or exits zero after `setResult('Failed')`.
- **TBD:** the final `category` list, and help-text fields for inputs (`label` is used by the example but not in plan §6).
- **TBD:** PowerShell SDK command names, and where the module ships inside a bundle (`ps_modules/TaskSdk` is assumed in the example).
- **TBD:** an API upload endpoint for bundles, besides `ci-server task import`.
- **O1:** SDK package name.
