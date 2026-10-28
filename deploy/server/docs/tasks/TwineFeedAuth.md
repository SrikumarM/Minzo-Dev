# TwineFeedAuth@1

> Status: implemented after v1, in batch T3-3 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Writes a temporary `.pypirc` file with upload credentials for Python package indexes, and points
the `PYPIRC_PATH` job variable at it. Later `twine upload` steps pass that file to publish
packages.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run twine itself. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose credentials the task uses for the upload URL in `feedUrl`. Needs `feedUrl`. Cannot be combined with `artifactFeed` or `pythonUploadServiceConnection`. |
| `feedUrl` | — | string | — | An upload URL | No | Upload endpoint that gets the `feedConnection` credentials, for example `https://feeds.example.internal/pypi/shared/upload/`. Needs `feedConnection`. |
| `artifactFeed` | — | connection:package-feed | — | One `package-feed` connection | No | Feed to upload to. The connection gives the upload URL and credentials. |
| `pythonUploadServiceConnection` | — | connection:package-feed | — | One `package-feed` connection | No | Connection to another index. Its credentials must be allowed to upload. |

## Outputs

None. The task sets the job variable `PYPIRC_PATH`, described below.

## Behaviour

1. Build the list of upload targets:
   - With `feedConnection` and `feedUrl` set: that one URL, with the `feedConnection`
     credentials, in a section named after the connection. Setting only one of the two, or the
     pair together with `artifactFeed` or `pythonUploadServiceConnection`, fails the task.
   - Otherwise: the connection in `artifactFeed`, then the connection in
     `pythonUploadServiceConnection`.
2. Write a `.pypirc` file under `$(Agent.TempDirectory)`, readable by the agent user only, with
   one section per target. The section name is the connection's name; it holds the
   connection URL as `repository`, and its user name and password. A token connection gives
   the user name `__token__` and the token as the password.
3. Set the job variable `PYPIRC_PATH` to the file path. Steps read it as `$(PYPIRC_PATH)` or as
   the environment variable `PYPIRC_PATH`.
4. Upload in a later step with `twine upload -r <section> --config-file $(PYPIRC_PATH) dist/*`.
5. Each run of the task writes a fresh file and deletes the file of the earlier run.
   Credentials from an earlier run are dropped.
6. The task does not set up a web proxy for twine.
7. The agent deletes the file when the job ends. The secret masker hides the passwords in the
   log.

## Examples

Upload a wheel to an internal index:

```yaml
steps:
  - task: TwineFeedAuth@1
    inputs:
      artifactFeed: python-internal
  - script: python -m twine upload -r python-internal --config-file $(PYPIRC_PATH) dist/*
```

## Migrating

See [task-map](../migration/task-map.md).
