# MavenFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Adds `<server>` credentials for Maven feeds to the agent user's `settings.xml`, so later Maven
steps in the job can resolve and deploy artifacts without a manual login.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run Maven itself. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose token the task uses for the feeds in `artifactsFeeds`. When it is set, `mavenServiceConnections` is ignored. |
| `artifactsFeeds` | — | string | — | Comma-separated feed names | No | Feeds to authenticate. Each name must match a `package-feed` connection, or the feed that `feedConnection` serves. Leave empty when you only need `mavenServiceConnections`. |
| `mavenServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Connections to other Maven repositories. Each one brings its own URL and token. Leave empty when you only need `artifactsFeeds`. |

## Outputs

None.

## Behaviour

1. Locate `settings.xml` for the agent user: `$HOME/.m2/settings.xml` on Linux and macOS,
   `%USERPROFILE%\.m2\settings.xml` on Windows. Create it when it does not exist.
2. Collect the feeds:
   - With `feedConnection`: the feeds in `artifactsFeeds`, all with the `feedConnection`
     token. `mavenServiceConnections` is ignored.
   - Otherwise: each feed in `artifactsFeeds` with the token of its matching connection, plus
     each connection in `mavenServiceConnections`.
3. Write one `<server>` entry per feed. The entry `id` is the feed name, or the repository id
   stored on the connection. The `<repository>` ids in the project POM must use the same ids.
4. An entry whose `id` already exists in `settings.xml`: TBD (replace or keep).
5. A build that passes its own file with `mvn -s` does not read this `settings.xml`. Copy the
   `<server>` entries into that file, or drop `-s`.
6. Whether the task restores the original `settings.xml` when the job ends: TBD.
7. The secret masker hides the tokens in the log.

## Examples

Authenticate an internal feed and one outside repository:

```yaml
steps:
  - task: MavenFeedAuth@1
    inputs:
      artifactsFeeds: maven-internal
      mavenServiceConnections: central-mirror
  - script: mvn -B deploy
```

## Migrating

See [task-map](../migration/task-map.md).
