# InstallPython@1

> Status: implemented after v1, in the second Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Selects a Python version from the agent's tool cache, downloading it first when it is missing,
and can put it on `PATH` for the rest of the job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows. On macOS, PyPy downloads, and CPython comes only from the tool cache (step 2). |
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

1. Look under `$(Agent.ToolsDirectory)/Python/<version>/<architecture>` for the newest cached
   version that fits `versionSpec`. Use it when one exists. A `versionSpec` that starts with
   `pypy`, such as `pypy3.10`, reads `PyPy/<Python version>/<architecture>` instead.
2. Otherwise, unless `disableDownloadFromRegistry: true`:
   1. Read the release registry: the public manifest of prebuilt Python builds on the git
      host, with `githubToken` when it is set. Unstable builds count only with
      `allowUnstable: true`. PyPy reads the PyPy project's release list.
   2. Download the newest fitting build for the agent's OS and architecture. On Linux the
      registry's builds are made for Ubuntu releases: the agent takes the build for its own
      `VERSION_ID` in `/etc/os-release`, else the build for the newest Ubuntu release, with a
      warning. The server's externals mirror is not used yet ([TD-101](../tech-debt.md#register)).
   3. Run the build's own setup script (`setup.sh`, or `setup.ps1` on Windows), which installs
      it into the tool cache and marks the folder complete. A PyPy build is extracted there
      instead, with a `bin/python` link to its interpreter on Linux.
   4. On macOS the task does not download CPython and fails with a message that says so: the
      registry's macOS builds install system-wide into `/Library/Frameworks` with `sudo`, which
      an agent running as the build user cannot do and which would share one install across
      jobs ([TD-213](../tech-debt.md#register)). A CPython already in the tool cache is used, and
      PyPy downloads as on Linux.
3. With `disableDownloadFromRegistry: true` and no cached match, the task fails.
4. Set the `pythonLocation` output. With `addToPath: true`, prepend the interpreter folder and
   its scripts folder to `PATH` for the later steps of the job. On Linux, CPython's `lib` folder
   is also prepended to `LD_LIBRARY_PATH`, for the setup script and the later steps, whatever
   `addToPath` says: the registry's builds look for `libpython` only in the tool cache folder
   they were built for, `/opt/hostedtoolcache`, and do not start from anywhere else without it.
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
