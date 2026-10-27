# InstallPython@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Selects a Python version from the agent's tool cache, downloading it first when it is missing,
and can put it on `PATH` for the rest of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `versionSpec` | — | string | `3.x` | A semver range or exact version, such as `3.12`, `3.11.9` or `>=3.10 <3.13`. A `pypy` prefix selects PyPy. | Yes | Python version to use. |
| `disableDownloadFromRegistry` | — | boolean | `false` | `true`, `false` | No | Never download. Use only versions already in the tool cache. |
| `allowUnstable` | — | boolean | `false` | `true`, `false` | No. Shown when `disableDownloadFromRegistry` = `false`. | Let the range select alpha, beta and release-candidate builds from the release registry. |
| `githubToken` | — | string | — | — | No. Shown when `disableDownloadFromRegistry` = `false`. | Token for reading the release registry on the git host, to stay clear of the anonymous rate limit. Pass it from a secret variable. |
| `addToPath` | — | boolean | `true` | `true`, `false` | No | Prepend the selected Python, and its scripts folder, to `PATH` for later steps. |
| `architecture` | — | pickList | `x64` | `x86`, `x64`, `arm64` | Yes | CPU architecture of the interpreter. |

## Outputs

| Output | Meaning |
|---|---|
| `pythonLocation` | Folder of the selected Python installation. Later steps can call the interpreter from here without relying on `PATH`. |

## Behaviour

1. Look under `$(Agent.ToolsDirectory)/Python` for the newest cached version that fits
   `versionSpec` and `architecture`. Use it when one exists.
2. Otherwise, unless `disableDownloadFromRegistry: true`:
   1. Read the release registry: the public manifest of prebuilt Python builds on the git
      host, with `githubToken` when it is set. Unstable builds count only with
      `allowUnstable: true`.
   2. Download the newest fitting build for the agent's OS and architecture. The agent takes
      it from the server's externals mirror when the mirror holds it, and from the registry
      otherwise.
   3. Install it into the tool cache and mark the folder complete.
3. With `disableDownloadFromRegistry: true` and no cached match, the task fails.
4. Set the `pythonLocation` output. With `addToPath: true`, prepend the interpreter folder and
   its scripts folder to `PATH` for the later steps of the job.
5. The task fails when no version fits, or when the download or install fails.

## Examples

```yaml
steps:
  - task: InstallPython@1
    inputs:
      versionSpec: '3.12'
  - script: python -m pip install -r requirements.txt && python -m pytest
```

Use only what the agent already has, and call it through the output:

```yaml
steps:
  - task: InstallPython@1
    name: py
    inputs:
      versionSpec: '3.11'
      disableDownloadFromRegistry: true
      addToPath: false
  - script: $(py.pythonLocation)/bin/python --version
```

## Migrating

See [task-map](../migration/task-map.md).
