# TwineFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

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
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose token the task uses for the upload URL in `feedUrl`. Needs `feedUrl`. When it is set, the other inputs are ignored. |
| `feedUrl` | — | string | — | An upload URL | No | Upload endpoint that gets the `feedConnection` token, for example `https://feeds.example.internal/pypi/shared/upload/`. Needs `feedConnection`. Cannot be combined with `pythonUploadServiceConnection`. |
| `artifactFeed` | — | string | — | One feed name | No | Feed to upload to. The name must match a `package-feed` connection. A name of the form `group/feed` keeps the slash in the repository name. |
| `pythonUploadServiceConnection` | — | connection:package-feed | — | One `package-feed` connection | No | Connection to another index. Its token must be allowed to upload. |

## Outputs

None. The task sets the job variable `PYPIRC_PATH`, described below.

## Behaviour

1. Build the list of upload targets:
   - With `feedConnection` and `feedUrl` set: that one URL, with the `feedConnection` token.
     The other inputs are ignored.
   - Otherwise: the feed in `artifactFeed`, then the connection in
     `pythonUploadServiceConnection`.
2. Write a `.pypirc` file under `$(Agent.TempDirectory)` with one section per target. The
   section name is the feed name, or the endpoint name stored on the connection.
3. Set the job variable `PYPIRC_PATH` to the file path.
4. Upload in a later step with `twine upload -r <section> --config-file $(PYPIRC_PATH) dist/*`.
5. Each run of the task writes a fresh file. Credentials from an earlier run are dropped.
6. The task does not set up a web proxy for twine.
7. The agent deletes the file when the job ends.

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
