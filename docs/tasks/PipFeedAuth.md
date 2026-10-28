# PipFeedAuth@1

> Status: implemented after v1, in batch T3-3 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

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
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose credentials the task uses for the index in `feedUrl`. Needs `feedUrl`. Cannot be combined with `artifactFeeds` or `pythonDownloadServiceConnections`. |
| `feedUrl` | — | string | — | A simple-index URL | No | Index that gets the `feedConnection` credentials, for example `https://feeds.example.internal/pypi/shared/simple/`. Needs `feedConnection`. |
| `artifactFeeds` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Feeds to use. Each name is a `package-feed` connection, which gives the index URL and credentials. |
| `pythonDownloadServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Connections to other indexes. Each brings its own URL and credentials. |
| `onlyAddExtraIndex` | — | boolean | `false` | `true`, `false` | No | Set no primary index. Every configured index becomes an extra index, and pip keeps its default index. |

## Outputs

None. The index URLs reach pip as job environment variables, described below.

## Behaviour

1. Build the list of indexes:
   - With `feedConnection` and `feedUrl` set: that one index, with the `feedConnection`
     credentials. Setting only one of the two, or the pair together with `artifactFeeds` or
     `pythonDownloadServiceConnections`, fails the task.
   - Otherwise: the connections in `artifactFeeds`, then those in
     `pythonDownloadServiceConnections`. The two inputs work the same way; both exist so that
     migrated pipelines compile.
2. Put the credentials into each URL, in the form `https://<user>:<password>@host/path/`, with
   the characters a URL cannot hold escaped. A token connection gives the user name `__token__`
   and the token as the password.
3. Set the environment variables that pip reads, for the later steps of the job:
   - `onlyAddExtraIndex: false`: the first index goes into `PIP_INDEX_URL`, the rest into
     `PIP_EXTRA_INDEX_URL`, separated by spaces.
   - `onlyAddExtraIndex: true`: all indexes go into `PIP_EXTRA_INDEX_URL`.
4. The secret masker hides the passwords in the log, the escaped forms too. Every later step,
   script steps too, can read the variables, as with any credential a job holds.
5. Each run of the task replaces `PIP_EXTRA_INDEX_URL`, and `PIP_INDEX_URL` unless
   `onlyAddExtraIndex` is `true`, in which case an earlier run's `PIP_INDEX_URL` stays.
   Credentials do not stack.
6. The task does not set up a web proxy. Set `http_proxy` and `https_proxy` in the step `env:`
   when pip needs one. An index on plain `http` also needs `PIP_TRUSTED_HOST` in the step that
   runs pip.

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
