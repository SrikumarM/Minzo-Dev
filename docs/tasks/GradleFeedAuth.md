# GradleFeedAuth@1

> Status: implemented after v1, in batch T3-3 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Prepares Gradle builds in the job to authenticate against Maven-style feeds. It finds the feed
URLs, writes an auth file that maps each one to the connection's credentials, and writes an init
script that hands those credentials to the matching repositories. Run it before the Gradle steps
that need the feeds. The task installs no credential plugin: Gradle's own init scripts do the
work.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run Gradle itself. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `buildFiles` | — | multiLine | — | Gradle files, one per line | No | Files to scan for feed URLs, such as `settings.gradle`, `settings.gradle.kts`, `build.gradle` and `build.gradle.kts`, relative to `System.DefaultWorkingDirectory`. A listed file that does not exist fails the task. |
| `repositoryUrl` | — | multiLine | — | Feed URLs, one per line | No | Feed URLs to authenticate. When set, the task uses only these URLs and does not scan `buildFiles` for URLs. |
| `feedConnection` | — | connection:package-feed | — | One `package-feed` connection | No | Connection whose credentials the task gives to every feed it found. Required when a feed URL is found. |
| `pluginToolVersion` | — | string | — | A plugin version | No | Accepted so that migrated pipelines compile. It has no effect, with a warning: the task installs no plugin. |
| `gradleUserHome` | — | filePath | — | — | No | Gradle user home folder that gets the init script. Empty means `GRADLE_USER_HOME` when that is set, otherwise `~/.gradle`. It must be the folder the later Gradle steps use. |

## Outputs

None. The task sets the job environment variable `GRADLE_FEED_AUTH_FILE`, described below.

## Behaviour

1. Decide which feed URLs to configure:
   - `repositoryUrl` set: those URLs only.
   - Otherwise, the quoted `http` and `https` URLs in the files listed in `buildFiles` whose
     host is the host of the `feedConnection` URL. URLs on other hosts, such as a public
     repository, never get the credentials.
   - Both empty: the same scan of `settings.gradle`, `settings.gradle.kts`, `build.gradle` and
     `build.gradle.kts` in `System.DefaultWorkingDirectory`, the ones that exist.
2. No feed URL found: the task succeeds and configures nothing.
3. A feed URL found without `feedConnection` fails the task. The platform job token does not
   reach outside feeds, so there is no other token source. A token connection gives the user
   name `token` and the token as the password.
4. For the rest of the job:
   - Write the auth file `gradle-feed-auth.json` in `Agent.TempDirectory`, readable by the
     agent user only, with each feed URL and its credentials.
   - Set the job environment variable `GRADLE_FEED_AUTH_FILE` to its path.
   - Write the init script `init.d/feed-auth-<hash>.gradle` into the Gradle user home folder,
     once per job.
5. The init script runs in every Gradle build that has `GRADLE_FEED_AUTH_FILE` set and does
   nothing in any other. It gives each Maven repository whose URL is in the auth file (ignoring
   case and a trailing `/`) the credentials, in `pluginManagement` and
   `dependencyResolutionManagement` of the settings, in `buildscript` and project repositories,
   and in the `maven-publish` repositories. Credentials a build file sets for such a repository
   are replaced.
6. Running the task again in the same job adds to the auth file. An entry for a feed URL that is
   already configured is replaced.
7. When the job ends, the agent deletes the init script and the auth file. An agent that stops
   mid-job leaves the script in the Gradle user home; it does nothing without the variable
   ([TD-184](../tech-debt.md#register)).
8. The task grants no access. The connection token must already be allowed to read or publish
   on each feed. The secret masker hides the tokens in the log.

## Examples

Scan the build files and use one connection:

```yaml
steps:
  - task: GradleFeedAuth@1
    inputs:
      buildFiles: |
        settings.gradle
        build.gradle
      feedConnection: maven-internal
  - script: ./gradlew build
```

Configure one known feed URL:

```yaml
steps:
  - task: GradleFeedAuth@1
    inputs:
      repositoryUrl: https://feeds.example.internal/maven/shared/
      feedConnection: maven-shared
  - script: ./gradlew publish
```

## Migrating

See [task-map](../migration/task-map.md).
