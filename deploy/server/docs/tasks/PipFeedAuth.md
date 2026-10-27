# PipFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Points `pip` at private Python package indexes for the rest of the job, with the credentials
built into the index URLs. Later `pip install` steps then download from those indexes.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run pip itself. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose token the task uses for the index in `feedUrl`. Needs `feedUrl`. When it is set, the other inputs are ignored. |
| `feedUrl` | — | string | — | A simple-index URL | No | Index that gets the `feedConnection` token. Needs `feedConnection`. Cannot be combined with `pythonDownloadServiceConnections`. |
| `artifactFeeds` | — | string | — | Comma-separated feed names | No | Feeds to use. Each name must match a `package-feed` connection, which gives the index URL and token. |
| `pythonDownloadServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Connections to other indexes. Each brings its own URL and token. |
| `onlyAddExtraIndex` | — | boolean | `false` | `true`, `false` | No | Set no primary index. Every configured index becomes an extra index, and pip keeps its default index. |

## Outputs

None. The index URLs reach pip as secret job variables, described below.

## Behaviour

1. Build the list of indexes:
   - With `feedConnection` and `feedUrl` set: that one index, with the `feedConnection`
     token. The other inputs are ignored.
   - Otherwise: the feeds in `artifactFeeds`, then the connections in
     `pythonDownloadServiceConnections`.
2. Put the token into each URL, in the form `https://<user>:<token>@host/path/`.
3. Set the job variables that pip reads:
   - `onlyAddExtraIndex: false`: the first index goes into `PIP_INDEX_URL`, the rest into
     `PIP_EXTRA_INDEX_URL`, separated by spaces.
   - `onlyAddExtraIndex: true`: all indexes go into `PIP_EXTRA_INDEX_URL`.
4. Both variables are secret, so the log masks them.
5. Each run of the task replaces the values set by an earlier run. Credentials do not stack.
6. The task does not set up a web proxy. Set `http_proxy` and `https_proxy` in the step `env:`
   when pip needs one.

## Examples

Install from an internal index and keep the public index as a fallback:

```yaml
steps:
  - task: PipFeedAuth@1
    inputs:
      artifactFeeds: python-internal
      onlyAddExtraIndex: true
  - script: pip install -r requirements.txt
```

## Migrating

See [task-map](../migration/task-map.md).
