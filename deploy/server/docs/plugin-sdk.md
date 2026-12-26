# Plugin SDK

> Status: implemented after v1 (2026-10-29), in ADR 0029. It was deferred from v1 on 2026-10-21.

This document explains how to add your own task to the platform. It covers the `task.yaml` manifest, the execution handlers, the environment a task process receives, the Node and PowerShell SDKs, bundle import and versioning.

Related: [tasks/README.md](tasks/README.md) (built-in catalogue), [logging-commands.md](logging-commands.md), [agents.md](agents.md), [api/agent-protocol.md](api/agent-protocol.md#get-tasksidversionzip), [api/rest.md](api/rest.md#post-apitasksimport), [examples/plugins/webhook-notify](../examples/plugins/webhook-notify/), ADR 0029.

Built-in tasks use the same manifest format with `execution.native: {}` (ADR 0007). The SDK has no dependency on any other CI product's task runtime.

A set of ready plugin tasks that set up the machine an agent runs on (packages, services, files, users, the registry, the firewall, IIS and more) lives in its own repository, [Minzo-Dev-tasks](https://github.com/SrikumarM/Minzo-Dev-tasks). Build its zips there and import them as below.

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
- [Decisions](#decisions)

## Bundle layout

A bundle is a folder (or a zip of it) with `task.yaml` at the root and the files its handler runs. A zip must have `task.yaml` at its own root, not inside a top folder. The bundle ships every file its handler needs except the SDK, which the agent provides ([Node SDK](#node-sdk)):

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
    type: connection:generic                 # resolved to MZ_CONNECTION_WEBHOOK_* env vars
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
    target: index.js                         # runs with Node.js 24 from the agent's tool cache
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
| `id` | UUID | yes | Identity of the task. Keep it the same across all versions. One id has one name, and one name one id |
| `name` | string | yes | Name used in YAML: `task: WebhookNotify@1`. A capital letter, then letters and digits, at most 64. It must not be the name of a built-in task of any tier, in any case |
| `version` | `major.minor.patch` | yes | Numbers without leading zeros, major 1 or more. The major is what YAML references (`@1`) |
| `friendlyName` | string | yes | Name shown in the UI |
| `description` | string | yes | One line, shown in the UI |
| `category` | string | yes | Free text, shown in the UI. The built-in catalogue uses `Build`, `Deploy`, `Package`, `Test`, `Tool`, `Utility`; use one of them where it fits |
| `minimumAgentVersion` | `major.minor.patch` | no | Oldest agent that can run the task |
| `demands` | string[] | no | Demands added to the job, for example `[ node ]`. Same syntax as `pool.demands` |
| `inputs` | list | no | Input definitions, see below |
| `outputs` | list | no | Output variables the task sets. Each item has `name`. The list documents them; a task sets any output with `setVariable` |
| `execution` | map | yes | Handler definitions, see [Execution handlers](#execution-handlers) |

Input fields:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `name` | string | yes | Input name: a letter, then letters, digits and `_`, at most 64. Built-in tasks keep the source catalogue's casing; plugins may use any casing. YAML matches it case-insensitively |
| `type` | string | yes | One of the [input types](#input-types) |
| `label` | string | no | Label for the UI |
| `helpMarkDown` | string | no | Accepted and ignored |
| `required` | bool | no | Compilation fails if a required input is missing |
| `default` | scalar | no | Applied when the input is not set. A `pickList` default must be one of its options, a `boolean` one `true` or `false`, an `int` one an integer |
| `options` | map | `pickList` only | Allowed values and their labels (`value: Label`) |

Any other key, at the top or in an input, fails the import. The compiler checks a step's inputs as it checks a built-in task's: required inputs, `pickList` and `boolean` values, and the project's connections.

Outputs are set at runtime with `setVariable(name, value, {output: true})`. Later jobs read them through `dependencies.<job>.outputs['<step>.<name>']`. See [expressions.md](expressions.md).

## Input types

| Type | Value in YAML | Reaches the task as |
|---|---|---|
| `string` | Single line | `INPUT_<NAME>` |
| `multiLine` | Multi-line string | `INPUT_<NAME>`, newlines kept |
| `boolean` | `true` / `false` | `INPUT_<NAME>`; read with `getBoolInput` |
| `pickList` | One key of `options`, matched without case | `INPUT_<NAME>`, the key as `options` declares it |
| `filePath` | Path, relative to the working directory or absolute | `INPUT_<NAME>`; read with `getPathInput` |
| `int` | Integer | `INPUT_<NAME>` |
| `secureFile` | Name of a secure file in the library | `INPUT_<NAME>` holds the path of the file, which the agent downloads to `MZ_TEMP` before the task starts, readable by the agent's user only. The file's pipeline permissions and checks apply ([environments-and-approvals.md](environments-and-approvals.md#checks-on-secure-files)) |
| `connection:<kind>` | Name of a service connection of that kind | `INPUT_<NAME>` plus `MZ_CONNECTION_<INPUTNAME>_*` |

A plugin input takes `connection:registry`, `connection:package-feed`, `connection:kubernetes`, `connection:generic` or `connection:git` (any git host with an API), the kinds the claim delivers to a step. `connection:cloud` is refused: only the built-in cloud tasks take one. A connection input names one connection; a comma-separated list is a compile error. A `connection:git` input takes a `github`, `gitlab` or `ms-git-repos` connection, and the agent checks the kind again when the step starts. A secure file or connection name must be known when the job starts, as for built-in tasks (TD-67, TD-75).

Connection kinds:

| Kind | Used for |
|---|---|
| `github`, `gitlab`, `ms-git-repos`, `generic-git` | Git hosts. A task input typed `connection:git` accepts `github`, `gitlab` and `ms-git-repos`; `generic-git` has no host API. |
| `registry` | Container registries |
| `package-feed` | npm, NuGet, Maven, Gradle, pip, twine and cargo feeds |
| `kubernetes` | A kubeconfig or cluster token |
| `cloud` | An account on AWS, Azure or OCI, for the built-in `CloudCommand@1` and `CloudCli@1` tasks |
| `code-quality` | Not a kind: the code-quality tasks take a `generic` connection |
| `external-ci` | Not a kind: the external-job tasks take a `generic` connection |
| `generic` | URL plus credentials for anything else (webhooks, REST). Its extra request headers are for `HttpRequest@1`; a plugin does not receive them |

## Execution handlers

| Handler | Manifest | How the agent runs it |
|---|---|---|
| `node` | `node: { target: index.js }` | `node <target>` with Node.js 24: the newest 24.x in the agent's tool cache that came from `https://nodejs.org/dist` with a verified sha256, else one the agent downloads from there into the cache the way `InstallNode@1` does. A download whose sha256 is not published fails, and a copy `InstallNode@1` cached from another mirror or without a checksum is not used. When neither works the step fails and names `InstallNode@1` and the tool cache |
| `pwsh` | `pwsh: { target: main.ps1 }` | The target script with PowerShell 7 (`pwsh -File`) |
| `powershell` | `powershell: { target: main.ps1 }` | The target script with Windows PowerShell 5.1 (`powershell.exe -File`), on Windows only |
| `process` | `process: { target: bin/notify, platforms: [linux-x64, windows-x64] }` | The target file. `platforms` lists where it runs: `linux-x64`, `linux-arm64`, `windows-x64`, `darwin-x64`, `darwin-arm64` |
| `native` | `native: {}` | Built into the agent. Built-in tasks only; an import refuses it |

- `target` is relative to the bundle root (`MZ_TASK_DIR`), must be a file of the bundle, and must stay inside it.
- When a manifest lists several handlers, the server pins them all and the agent picks one at run time in a fixed order: `process` when its `platforms` list the agent's `<os>-<arch>`, then `node`, then `pwsh` when `pwsh` is on `PATH`, then `powershell` on a Windows agent. A step whose bundle has no handler the agent can run fails and names the handlers.
- A `process` target runs as written. On Windows, a target without an extension runs as `<target>.exe` when that file exists. On Linux and macOS the agent sets the execute bits, so a bundle zipped on Windows works.
- The process starts in `System.DefaultWorkingDirectory`, with the [environment contract](#environment-contract).
- Results, variables and issues reach the agent only through `##mz[...]` logging commands on stdout. The SDKs write them for you. See [logging-commands.md](logging-commands.md).
- A task asks the agent to restart its machine after the job by writing `##mz[task.restart delay=<seconds>;postDelay=<seconds>]<message>` ([logging-commands.md](logging-commands.md#taskrestart)); the SDKs have no function for it. It needs agent 1.0.11 or later, so set `minimumAgentVersion: 1.0.11`: an older agent ignores the command with a warning.
- Output is masked like any other step output.
- Output on stderr never fails the step, whatever the step's inputs hold: a plugin input named `failOnStderr` is the task's own.
- The step fails when the process exits non-zero, even after `setResult('Succeeded')`. It fails when the process wrote `##mz[task.complete result=Failed]`, even if it exits 0. `SucceededWithIssues` with exit 0 gives `SucceededWithIssues`. Without `task.complete`, exit 0 succeeds.
- An agent older than `minimumAgentVersion` fails the step with `task <name> needs agent <v> or later; this agent is <v>`. A development build (`dev`) runs every task. An agent built before plugin tasks ignores `task.id` and fails the step with `the task <name>@<version> is not available on this agent`. The server does not route plugin steps by agent version, and `minimumAgentVersion` is checked only by the agent that runs the step; give such pools a demand, or upgrade their agents.

## Environment contract

| Variable | Contents |
|---|---|
| `INPUT_<NAME>` | Input value, with the task's defaults applied. A name is upper-cased, with every character other than `A-Z`, `0-9` and `_` (such as `.` and a space) as `_`; the same rule maps every name below |
| `MZ_VAR_<NAME>` | Each non-secret variable, such as `MZ_VAR_BUILD_BUILDNUMBER` |
| `MZ_SECRET_<NAME>` | Each secret variable the step's `env:` maps, by the variable's name. A secret never reaches a step on its own ([variables.md](variables.md#secret-variables)); `env: { TOKEN: $(deployToken) }` sets `TOKEN` and `MZ_SECRET_DEPLOYTOKEN`. The SDK reads and deletes these on load. Their values are masked |
| `MZ_CONNECTION_<INPUTNAME>_URL` | URL of the connection selected in a `connection:<kind>` input |
| `MZ_CONNECTION_<INPUTNAME>_SCHEME` | Its auth scheme, by the auth fields the connection has ([api/rest.md](api/rest.md#apiconnections)): `token`, `basic` (a username and password), `kubeconfig` or `none` |
| `MZ_CONNECTION_<INPUTNAME>_AUTH_<KEY>` | Each secret auth value: `TOKEN`, `PASSWORD`, `KUBECONFIG`. Masked like every connection secret ([api/agent-protocol.md](api/agent-protocol.md#connections)) |
| `MZ_CONNECTION_<INPUTNAME>_DATA_<KEY>` | Each other auth value: `USERNAME`, `CACERT`, `INSECURE` (`true`) |
| `MZ_TASK_DIR` | Bundle folder on the agent |
| `MZ_WORKSPACE` | `$(Pipeline.Workspace)` |
| `MZ_TEMP` | Agent temp folder for this job |
| `MZ_SERVER_URI` | Server URL, `$(System.ServerUri)` |
| `MZ_AGENT_VERSION` | Agent version |
| `NODE_PATH` | The agent's SDK folder `node_modules` first, so `require('@ci/task-sdk')` works |
| `PSModulePath` | The agent's SDK folder first, so `Import-Module TaskSdk` works |

The rest of the step's environment is as for any step ([variables.md](variables.md#environment-variable-mapping)): the non-secret variables by their environment names, and the step's `env:`. A name starting with `INPUT_`, `MZ_VAR_`, `MZ_SECRET_` or `MZ_CONNECTION_` comes only from the step itself. A variable such as `input.groups`, or the agent's own environment, cannot fill in an input that the step leaves out.

There is no `MZ_ACCESS_TOKEN`: the job token never enters a step's environment ([security.md](security.md#3-into-the-step)), and what a token for steps may call is still open ([security.md](security.md#open-items)).

Example for the webhook-notify step below:

```
INPUT_WEBHOOK=release-chat
INPUT_MESSAGE=orders-api 20261020.3 deployed to production
INPUT_SEVERITY=info
MZ_CONNECTION_WEBHOOK_URL=https://chat.example.internal/hooks/release
MZ_VAR_BUILD_BUILDNUMBER=20261020.3
MZ_CONNECTION_WEBHOOK_SCHEME=token
MZ_CONNECTION_WEBHOOK_AUTH_TOKEN=***
MZ_TASK_DIR=/var/lib/minzo/_work/_temp/task-WebhookNotify-3141592653
MZ_AGENT_VERSION=1.0.0
```

## Node SDK

Package: `@ci/task-sdk`, CommonJS, without dependencies. Source: [deploy/client/sdk/node](../deploy/client/sdk/node/), under 300 lines. The agent embeds it and writes it to `_work/_tasks/_sdk/<agent version>/node_modules/@ci/task-sdk`, which `NODE_PATH` names, so a bundle does not vendor it. A bundle's own `node_modules` still wins, by normal Node resolution.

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
| `getInput` | `INPUT_<NAME>`; an empty value is `undefined`. With `required: true`, a missing value throws, which fails the task |
| `getBoolInput` | `INPUT_<NAME>` parsed as a boolean: `true` in any case is true |
| `getPathInput` | `INPUT_<NAME>` resolved against the working directory |
| `getVariable` | `MZ_VAR_<NAME>`, or a secret captured from `MZ_SECRET_<NAME>` at load |
| `setVariable` | Writes `##mz[task.setvariable variable=<name>;isSecret=…;isOutput=…]<value>` |
| `setSecret` | Writes `##mz[task.setsecret]<value>`; the value is masked from then on |
| `getConnection` | `MZ_CONNECTION_<INPUT>_URL`, `_SCHEME`, `_AUTH_*`, `_DATA_*`; `auth` and `data` are keyed by the lower-cased field, such as `auth.token`. Throws when the step received no such connection |
| `logIssue` | Writes `##mz[task.logissue type=…;sourcepath=…;linenumber=…;columnnumber=…;code=…]<message>` |
| `setResult` | Writes `##mz[task.complete result=…]<message>` |
| `which` | Searches `PATH`, with `PATHEXT` on Windows. With `required: true`, a missing tool throws |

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

Module: `TaskSdk`, source [deploy/client/sdk/powershell/TaskSdk](../deploy/client/sdk/powershell/TaskSdk/), under 300 lines, for PowerShell 7 and Windows PowerShell 5.1. It has the same surface as the Node SDK. The agent writes it to `_work/_tasks/_sdk/<agent version>/TaskSdk` and puts that folder first on `PSModulePath`, so a script runs `Import-Module TaskSdk` and a bundle does not ship it.

| Node | PowerShell |
|---|---|
| `getInput(name, required)` | `Get-TaskInput -Name <name> [-Required]` |
| `getBoolInput(name, required)` | `Get-TaskBoolInput -Name <name> [-Required]` |
| `getPathInput(name, required)` | `Get-TaskPathInput -Name <name> [-Required]` |
| `getVariable(name)` | `Get-TaskVariable -Name <name>` |
| `setVariable(name, value, {secret, output})` | `Set-TaskVariable -Name <name> -Value <value> [-Secret] [-Output]` |
| `setSecret(value)` | `Set-TaskSecret -Value <value>` |
| `getConnection(input)` | `Get-TaskConnection -Input <name>` (returns `Url`, `Scheme`, `Auth`, `Data`; the parameter is `-InputName`, with the alias `-Input`) |
| `logIssue(type, message, opts)` | `Write-TaskIssue -Type <error-or-warning> -Message <m> [-SourcePath] [-LineNumber] [-ColumnNumber] [-Code]` |
| `setResult(result, message)` | `Set-TaskResult -Result <Succeeded, SucceededWithIssues or Failed> [-Message <m>]` |
| `which(tool, required)` | `Find-TaskTool -Name <tool> [-Required]` |

Example (`main.ps1`, handler `pwsh`):

```powershell
Import-Module TaskSdk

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
minzo-server task import ./examples/plugins/webhook-notify    # a folder
minzo-server task import ./webhook-notify-1.0.0.zip           # or a zip
```

The command reads the database and object-store settings of `minzo-server serve` ([configuration.md](configuration.md)). Or import through the API, with the `tasks.import` permission (Admin): `POST /api/tasks/import` with the zip as the body and `Content-Type: application/zip` ([api/rest.md](api/rest.md#post-apitasksimport)), or the **Import task** button of the **Tasks** screen, under Agents in the web UI (`/agents/tasks`), which takes several zips at once and lists the imported tasks ([web-ui.md](web-ui.md#13-tasks)). Every way runs the same checks, writes a `task.import` audit row, and:

1. checks the bundle and `task.yaml` (below); a folder is zipped first, with the same rules
2. stores the zip in the object store under `tasks/<id>/<version>-<random>.zip`
3. inserts a `plugin_tasks` row: id, version, manifest, object key, sha256, size, who imported it and when

The bundle rules:

- At most 100 MiB zipped, 500 MiB unzipped and 5,000 entries.
- Every entry name is a plain relative path: no leading `/`, no `..`, no backslash or drive colon. No two names differ only in letter case.
- Files and folders only: a link or any other special entry is refused, also in a folder import.
- A folder import leaves out every file and folder whose name starts with a dot, such as `.git`, `.env` and `.npmrc`. A zip is taken as it is.
- `task.yaml` at the root, valid against the [reference](#taskyaml-reference), and every handler `target` a file of the bundle.
- A version is imported once. Importing the same id and version again is refused (`409 exists`; the CLI exits 1), whatever the content: a bundle never changes. Raise the version instead.
- An id keeps its name: another id under a name taken in any case, or the same id under a new name, is refused.

The task then appears on the Tasks screen of the web UI and in `GET /api/tasks`.

## Deleting a bundle

A holder of `tasks.delete` deletes one imported version, or a task with every version, from the Tasks screen or with `DELETE /api/tasks/{id}/versions/{version}` and `DELETE /api/tasks/{id}` ([api/rest.md](api/rest.md#delete-apitasksidversionsversion)), from a signed-in browser session. There is no CLI command.

- The server refuses (`409 in_use`) while a run that has not finished uses the version, and names that run. Wait for it or cancel it.
- After a version goes, new compiles of `Name@major` pin the next highest version of that major. With none left, pipelines that use `Name@major` fail to compile.
- A rerun of a finished run keeps its plan, so its jobs that run a deleted version fail. Delete only versions nothing needs again.
- The bundle is deleted from the object store by the deletion sweep. The same version can then be imported again, also with other content: the job message pins the new sha256, and the agent downloads the bundle again instead of using its cached zip.
- Deleting every version frees the name for any id.

## Agent cache

When a job runs a plugin task, the agent downloads the bundle once, with its short-lived agent access token:

```
GET /api/agent/v1/tasks/<id>/<version>.zip
```

It checks the zip against the `sha256` the job message pins and keeps it at:

```
_work/_tasks/<name>_<id>/<version>.zip
```

Every step that runs the task checks the cached zip against the pinned `sha256` again, and downloads it again when it does not match, with a warning. Then it extracts the zip, with the rules of every agent extraction (no entry outside the folder, no link that leaves it), into a new folder under the job's temp folder (`_work/_temp/task-<name>-<random>`), which the job empties at its end. Extracted files are never reused by another step or job, so an earlier job cannot change what a later one runs, and neither can a server that serves other content under the same id and version. The agent never prunes old zips (TD-219). Native tasks have no bundle.

## Versioning

- YAML references a **major** version: `task: WebhookNotify@1`.
- At compile time the server resolves `Name@Major` against the built-in catalogue first. Only when no built-in task has the name does it look at the imported plugin tasks, and it takes the **highest imported `Major.x.y`** and pins it in the plan with the task id. With `1.0.0` and `1.2.0` imported, `@1` pins `1.2.0`, and the JobMessage carries `"version": "1.2.0"`, the id, the bundle's sha256 and the handlers. The manifest's `demands` join the job's demands, as a built-in task's do.
- Importing `1.3.0` later changes new runs only. Queued and running runs keep `1.2.0`. A rerun uses its run's plan, so it also keeps `1.2.0`. Keep old bundles available.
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

It uses the global `fetch` of Node.js 24, and sets the declared output `statusCode`.

Import it:

```bash
minzo-server task import ./examples/plugins/webhook-notify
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

## Decisions

Settled when the plugin tasks were built after v1 (ADR 0029):

- **Handler choice:** the server pins every handler the manifest lists; the agent tries `process` (when its `platforms` list the agent), then `node`, then `pwsh` (when on `PATH`), then `powershell` (Windows only). See [Execution handlers](#execution-handlers).
- **`process` target names:** the target as written; on Windows `<target>.exe` when the target has no extension and that file exists.
- **SDK delivery:** the agent provides both SDKs, embedded in its binary, on `NODE_PATH` and `PSModulePath`; bundles need not vendor them but must ship every other dependency. The PowerShell module is imported as `Import-Module TaskSdk`.
- **Import rules:** the bundle and manifest rules of [Importing a bundle](#importing-a-bundle); an existing (id, version) is refused.
- **Agent older than `minimumAgentVersion`:** the step fails with `task <name> needs agent <v> or later; this agent is <v>`; a `dev` agent passes.
- **`MZ_VAR_<NAME>`:** upper-cased, with `.`, space and every other character outside `A-Z`, `0-9` and `_` as `_`.
- **`MZ_CONNECTION_<INPUTNAME>_SCHEME`:** `token`, `basic`, `kubeconfig` or `none`, by the connection's auth fields.
- **Result:** a non-zero exit fails the step even after `setResult('Succeeded')`; `task.complete result=Failed` fails it even after exit 0; `SucceededWithIssues` with exit 0 gives `SucceededWithIssues`.
- **`category` and help text:** `category` is free text, the built-in list a recommendation; `label` is optional and `helpMarkDown` accepted and ignored.
- **PowerShell SDK names:** the names in the table above are final.
- **API upload:** `POST /api/tasks/import` (permission `tasks.import`), beside `minzo-server task import`.
- **O1, the SDK package name:** `@ci/task-sdk`.
- **Bundle download:** any enabled agent may download any imported task with its agent access token, without the job token: a bundle holds no secret ([api/agent-protocol.md](api/agent-protocol.md#get-tasksidversionzip)). The agent caches the checked zip, checks it again on every use and extracts it for each step under the job's temp folder.
- **Node.js:** only a copy from `https://nodejs.org/dist` whose sha256 was verified.
- **Older agents:** no server-side routing by agent version. An agent built before plugin tasks ignores `task.id` and fails the step with `the task <name>@<version> is not available on this agent`. The server does not route plugin steps by agent version, and `minimumAgentVersion` is checked only by the agent that runs the step.
- **`MZ_ACCESS_TOKEN`:** not set, unlike the first design: the job token never enters a step's environment.
