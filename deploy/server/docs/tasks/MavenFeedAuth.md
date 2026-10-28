# MavenFeedAuth@1

> Status: implemented after v1, in batch T3-3 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Adds `<server>` credentials for Maven feeds to the agent user's `settings.xml`, so later Maven
steps in the job can resolve and deploy artifacts without a manual login. The entries are taken
out again when the job ends.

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
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose credentials the task writes under each id in `artifactsFeeds`. When it is set, `mavenServiceConnections` is ignored with a warning. |
| `artifactsFeeds` | — | string | — | Comma-separated server ids | No | The `<server>` ids that get the `feedConnection` credentials, such as `maven-internal`. Needs `feedConnection`; empty means one entry named after `feedConnection`. |
| `mavenServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | Connections to Maven repositories. Each one gets an entry whose id is the connection's name. |

## Outputs

None.

## Behaviour

1. Locate `settings.xml` for the agent user: `$HOME/.m2/settings.xml` on Linux and macOS,
   `%USERPROFILE%\.m2\settings.xml` on Windows. Create it when it does not exist. Maven reads
   the file of the user's home as Java sees it; run the agent with `HOME` set to that home.
   A UTF-8 byte order mark is kept. A file that declares another encoding fails the task:
   save it as UTF-8.
2. Collect the entries:
   - With `feedConnection`: one per id in `artifactsFeeds`, all with the `feedConnection`
     credentials. `mavenServiceConnections` is ignored, with a warning.
   - Otherwise: one per connection in `mavenServiceConnections`, with its own credentials.
     `artifactsFeeds` without `feedConnection` fails the task, because the platform has no
     feeds of its own to look a name up in.
3. Write one `<server>` entry per id. A token connection gives the user name `token` and the
   token as the password, which token feeds accept. The `<repository>` and
   `<distributionManagement>` ids in the project POM must use the same ids.
4. An entry whose `id` already exists in `settings.xml` is replaced where it stands; the others
   are added to `<servers>`. Everything else in the file stays as it is. An entry of the same id
   from a later run of the task in the job replaces this one. The file is replaced in one step,
   through a temporary file beside it, so a failed write leaves the old file whole.
5. A build that passes its own file with `mvn -s` does not read this `settings.xml`. Copy the
   `<server>` entries into that file, or drop `-s`.
6. While the job runs, the file can be read by the agent user only. When the job ends, the agent
   reads the file as it is then and takes out only the entries this job wrote that are still
   unchanged, putting back the entries they replaced. Changes other steps or agents made to the
   file stay. A file the job made is deleted when nothing else was added to it; a file that is
   back as it was gets its permissions back.
7. The secret masker hides the tokens in the log.

Two agents that run under one user share the file: each sees the other's entries while both
jobs run, an agent that stops mid-job leaves its entries there, and when both jobs write the
same id, the job that ends last can put back the other job's entry
([TD-183](../tech-debt.md#register)). Give each agent a user of its own.

## Examples

Authenticate an internal feed and one outside repository:

```yaml
steps:
  - task: MavenFeedAuth@1
    inputs:
      mavenServiceConnections: maven-internal,central-mirror
  - script: mvn -B deploy
```

One connection that serves two repository ids:

```yaml
steps:
  - task: MavenFeedAuth@1
    inputs:
      feedConnection: maven-shared
      artifactsFeeds: releases,snapshots
  - script: mvn -B deploy
```

## Migrating

See [task-map](../migration/task-map.md).
