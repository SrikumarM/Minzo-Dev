# InstallTaskNodeRunner@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Dep. Deprecated at the source; spec only, not planned.
>
> Kept for completeness only. Replacement: none is needed for tasks, because the agent bundles
> the node24 runtime that runs `node` plugin handlers. To put a Node.js version on `PATH` for
> scripts, use `InstallNode@1`.

## Purpose

At the source, this task installs an older Node.js runtime that the agent then uses to run
JavaScript tasks written for that runtime. The platform's agent ships one node24 runtime for
`node` handlers (see [../plugin-sdk.md](../plugin-sdk.md)), so the task has no job to do.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | None. The compiler rejects the task. |
| Automatic demands | None. |
| Pool | Agent pools, if it were built. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `nodeVersion` | `runnerVersion`, `installVersion` | pickList | `6` | `6` (Node.js 6.17.1), `10` (Node.js 10.24.1), `16` (Node.js 16.20.2) | Yes | Major version of the task runtime to install. |

## Outputs

None.

## Behaviour

1. The compiler rejects the task with an error that says it is deprecated and names
   `InstallNode@1`.
2. For reference, the source behaviour: download the chosen Node.js build into the tools
   directory and register it as a runtime for JavaScript tasks in the rest of the job.

## Examples

What a converted pipeline contains, and what to write instead:

```yaml
steps:
  # Rejected at compile time: deprecated, not planned.
  - task: InstallTaskNodeRunner@1
    inputs:
      runnerVersion: '16'
  # Use this to get a Node.js version for scripts.
  - task: InstallNode@1
    inputs:
      version: '16.x'
```

The inputs of `InstallNode@1` are not final.

## Migrating

See [task-map](../migration/task-map.md).
