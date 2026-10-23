# CondaEnv@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. There is no replacement task: call `conda` from a `bash` or `script`
> step instead.

## Purpose

Creates or reuses a Conda environment, installs packages into it, and activates it for the
later steps of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. Conda must be on `PATH`, or the `CONDA` environment variable must point at the install. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `createCustomEnvironment` | — | boolean | `false` | `true`, `false` | No | Create, or reuse, a named environment instead of working in `base`. Recommended on self-hosted agents. |
| `environmentName` | — | string | — | — | Yes, when `createCustomEnvironment` = `true` | Name of the environment to create, or to reactivate when it exists. |
| `packageSpecs` | — | string | `python=3` | Space-separated package specs | No | Packages to install in the environment. |
| `updateConda` | — | boolean | `true` | `true`, `false` | No | Update Conda itself first. This changes the install on `PATH` or under `CONDA`. |
| `installOptions` | — | string | — | — | No. Shown when `createCustomEnvironment` = `false`. | Extra space-separated arguments for `conda install`. |
| `createOptions` | — | string | — | — | No. Shown when `createCustomEnvironment` = `true`. | Extra space-separated arguments for `conda create`. |
| `cleanEnvironment` | — | boolean | `false` | `true`, `false` | No. Shown when `createCustomEnvironment` = `true`. | Delete an existing environment of the same name and create it again. Without it, the task reactivates the existing one. |

## Outputs

None.

## Behaviour

1. Find Conda through the `CONDA` environment variable, or else on `PATH`. Not found: the task
   fails.
2. With `updateConda: true`, update Conda.
3. With `createCustomEnvironment: false`, run `conda install` in `base` with `packageSpecs`
   and `installOptions`.
4. With `createCustomEnvironment: true`:
   - The environment exists and `cleanEnvironment: false`: reuse it.
   - The environment exists and `cleanEnvironment: true`: delete it, then create it.
   - Otherwise, run `conda create` with `environmentName`, `packageSpecs` and `createOptions`.
5. Activate the environment for later steps by prepending its folders to `PATH` and setting
   `CONDA_DEFAULT_ENV` and `CONDA_PREFIX` for the job.

## Examples

```yaml
steps:
  - task: CondaEnv@1
    inputs:
      createCustomEnvironment: true
      environmentName: build-py311
      packageSpecs: python=3.11 numpy pandas
      updateConda: false
```

The same work in a script step, which is the supported way:

```yaml
steps:
  - bash: |
      conda create --yes --name build-py311 python=3.11 numpy pandas
      echo "##ci[task.prependpath]$(conda info --base)/envs/build-py311/bin"
```

## Migrating

See [task-map](../migration/task-map.md).
