# ADR 0029: Plugin tasks are imported as immutable bundles, pinned at compile and run by the agent with its own SDKs

> Status: Accepted. Builds on [ADR 0007](0007-native-task-catalogue-plugin-sdk.md) (native catalogue and own plugin SDK) and [ADR 0028](0028-tier2-tasks-ship-by-manifest.md) (the tool cache). It settles the open items of [plugin-sdk.md](../plugin-sdk.md#decisions).

**Status:** Accepted (2026-10-29)

This record answers the request to build the plugin SDK after v1: a team writes a task as a `task.yaml` bundle with a Node, PowerShell or native process handler, an admin imports it, and pipelines run it as `Name@Major` like a built-in task.

## Context

- [plugin-sdk.md](../plugin-sdk.md) designed the bundle, the handlers and the environment contract, and left open the import rules, the handler choice, the SDK delivery and package name, the Node runtime, and who may download a bundle.
- The agent module requires only `golang.org/x/sys`: it cannot parse YAML, so everything the agent needs about a task must arrive in the job message as JSON.
- The design's externals route, which would serve a Node runtime, is not built ([TD-101](../tech-debt.md#register)). The installer tasks already download and check Node into the tool cache ([ADR 0028](0028-tier2-tasks-ship-by-manifest.md)).
- Secret variables never reach a step on their own, and the job token never enters a step's environment ([security.md](../security.md#3-into-the-step)).

## Decision

**Storage.** Migration `0020_plugin_tasks.sql` adds `plugin_task_names` (one row per task id, with a unique index on `lower(name)`) and `plugin_tasks` (id, version text and major, minor and patch numbers, manifest JSON, object key, sha256, size, who imported it and when; unique on id and version). The name table enforces "one id per name, one name per id" with a plain unique index. The bundle zip goes to the object store under `tasks/<id>/<version>-<random>.zip`.

**Import.** `ci-server task import <folder|zip>` and `POST /api/tasks/import` (permission `tasks.import`, body the zip as `application/zip`) share one function, which writes the row and a `task.import` audit row in one transaction. The rules: at most 100 MiB zipped, 500 MiB unzipped and 5,000 entries; plain relative names only, no link or special entry, no two names that differ only in case; a strict `task.yaml` (an unknown key fails) whose name is not a built-in task's in any case; handlers from the table, `native` refused, every target a file of the bundle; `connection:ssh` refused. A folder import leaves out every dot entry (`.git`, `.env`, `.npmrc`). A version is imported once: the same id and version again is `409 exists`, whatever the content. A check keeps the version text and its numbers equal, so the two unique keys agree.

**Resolution.** The compiler resolves `Name@Major` against the built-in catalogue first, then against `plugin_tasks`, taking the highest imported `Major.x.y`. The plan pins the version and the task id; the job message adds the id, the bundle's sha256, every handler of the manifest, `minimumAgentVersion` and the type of each `secureFile` and connection input, and applies the input defaults. Inputs, connections and `demands` are checked and routed as for a built-in task.

**Handler choice on the agent.** The fixed order `process` (when its `platforms` list the agent), `node`, `pwsh` (when on `PATH`), `powershell` (Windows only). On Windows a `process` target without an extension runs as `<target>.exe` when that file exists. A non-zero exit fails the step even after `setResult('Succeeded')`; `task.complete result=Failed` fails it even after exit 0. An agent older than `minimumAgentVersion` fails the step; a `dev` agent runs every task.

**Bundle download.** `GET /api/agent/v1/tasks/{id}/{version}.zip` takes the agent secret alone: any enabled agent may download any imported task. A bundle is code an admin imported for every project to run and holds no secret, so tying it to a running dispatch would add a check without protecting more. The agent caches the zip at `_work/_tasks/<name>_<id>/<version>.zip`, checks it against the pinned sha256 on every use (downloading it again on a mismatch), and extracts it for each step into a new folder under the job's temp folder, which the job empties. Extracted code is never reused across steps or jobs, so neither an earlier job (a fork run included) nor a server serving other content under the same version can change what runs. The server does not route plugin steps by agent version: an agent built before plugin tasks fails the step with `the task <name>@<version> is not available on this agent`.

**Node runtime.** The `node` handler runs the newest Node.js 24.x in the tool cache whose marker records a download from `https://nodejs.org/dist` with a verified sha256, else downloads one from there into the cache through the code path of `InstallNode@1`. Without a published sha256 that download fails. A copy `InstallNode@1` cached from another mirror, or without a checksum, is not used. TD-101 stays open for agents without internet access.

**SDKs.** The agent embeds `@ci/task-sdk` (`deploy/client/sdk/node`, CommonJS, no dependencies) and the `TaskSdk` PowerShell module (`deploy/client/sdk/powershell/TaskSdk`), writes them once per agent version under `_work/_tasks/_sdk/<version>`, and puts them first on `NODE_PATH` and `PSModulePath`. A bundle ships every other dependency.

**Environment.** `INPUT_*`, `CI_VAR_*` for non-secret variables, `CI_SECRET_*` only for the secret variables the step's `env:` maps, `CI_CONNECTION_<INPUT>_*` with `SCHEME` one of `token`, `basic`, `kubeconfig`, `none`, and a `secureFile` input as the path of the downloaded file. There is no `CI_ACCESS_TOKEN`, unlike the first design: the job token stays out of every step's environment.

**UI.** The Tasks screen was removed in M14d, so the Guide home lists the plugin tasks (a Plugin chip and the version) and shows **Import task** to holders of `tasks.import`.

## Options considered

| Option | For | Against |
|---|---|---|
| A unique `(lower(name))` index on `plugin_tasks` itself | One table | Every version repeats the name, so the index would refuse the second version of the same task |
| **A name table keyed by task id** | One id per name and one name per id, enforced by the database | A second table |
| Bundles vendor the SDK (`node_modules`, `ps_modules`) | No agent change | Every bundle carries a copy; an SDK fix needs every bundle re-imported |
| **The agent provides the SDK** | One copy per agent version; bundles stay small | The SDK changes with the agent, so it must stay compatible |
| Serve Node from the server (externals) | Agents need no internet | TD-101 is a separate piece of work; the installer download already exists |
| Bundle download only for a task the agent's running dispatch pins | Narrower | A lookup on every download, for code that is not secret |
| Extract once into `_work/_tasks` and reuse the folder | One extraction per version | A job can rewrite the files a later job runs, and nothing checks them again |
| `CI_ACCESS_TOKEN` with the job token, as first designed | Plugins could call the agent API | Breaks the rule that the job token never enters a step; what a step token may call is still open |

## Consequences

- A plugin task runs on every agent kind the manifest's handlers allow, with no runtime installed by hand where the agent can reach the Node mirror.
- An imported version cannot be removed ([TD-218](../tech-debt.md#register)); the agent never prunes its cache ([TD-219](../tech-debt.md#register)); a plugin task has no Guide page ([TD-220](../tech-debt.md#register)); an import holds the bundle in memory ([TD-217](../tech-debt.md#register)).
- TD-05 now tracks the Node 24 line of the `node` handler; TD-101 no longer waits for plugin tasks.

## Action items

1. [x] Migration 0020, the import function, the CLI command and the API route.
2. [x] Compile-time resolution and the job message fields.
3. [x] The agent's bundle cache, handlers and environment, and the two SDKs.
4. [x] The Guide's plugin task list and Import button.
5. [x] Docs: plugin-sdk.md, the agent protocol, the REST API, rbac.md, web-ui.md, configuration.md, security.md.
