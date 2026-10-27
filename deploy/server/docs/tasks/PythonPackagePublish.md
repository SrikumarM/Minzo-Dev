# PythonPackagePublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `TwineFeedAuth@1` plus a `script` step that runs `twine upload`.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Builds a source distribution of a Python package, and optionally a universal wheel, then uploads
them to a package index with `twine`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. Python must be on `PATH`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `pypiConnection` | `serviceEndpoint` | connection:package-feed | — | One `package-feed` connection | Yes | Connection to the package index. It gives the upload URL and the credentials. |
| `packageDirectory` | `wd` | filePath | — | — | Yes | Folder of the package, where `setup.py` is. |
| `alsoPublishWheel` | `wheel` | boolean | `false` | `true`, `false` | No | Also build and upload a universal (pure Python) wheel. |

## Outputs

None.

## Behaviour

1. Install or upgrade `twine` and `wheel` with the Python on `PATH`. Whether the task uses a
   private virtual environment for this: TBD.
2. In `packageDirectory`, run `python setup.py sdist`.
3. With `alsoPublishWheel: true`, also run `python setup.py bdist_wheel --universal`.
4. Write a temporary `.pypirc` with the URL and credentials of `pypiConnection`, and run
   `twine upload` for the files in `dist/`.
5. Delete the temporary `.pypirc`. The secret masker hides the credentials in the log.
6. A non-zero exit code from any command fails the task.

## Examples

```yaml
steps:
  - task: PythonPackagePublish@1
    inputs:
      pypiConnection: python-internal
      packageDirectory: src/acme_tools
      alsoPublishWheel: true
```

## Migrating

See [task-map](../migration/task-map.md).
