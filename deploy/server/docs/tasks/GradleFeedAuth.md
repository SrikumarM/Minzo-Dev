# GradleFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Prepares Gradle builds in the job to authenticate against Maven-style feeds. It finds the feed
URLs, installs a Gradle credential plugin, and writes an init script that hands each feed its
token. Run it before the Gradle steps that need the feeds.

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
| `buildFiles` | — | multiLine | — | Gradle files, one per line | No | Files to scan for feed URLs, such as `settings.gradle`, `settings.gradle.kts`, `build.gradle` and `build.gradle.kts`. List `settings.gradle` when it holds a `plugins {}` block, so the task can read the plugin version there. |
| `repositoryUrl` | — | multiLine | — | Feed URLs, one per line | No | Feed URLs to authenticate. When set, the task uses only these URLs and does not scan `buildFiles` for URLs. |
| `feedConnection` | — | connection:package-feed | — | One `package-feed` connection | No | Connection whose token the task gives to every feed it found. Without it, see Behaviour step 3. |
| `pluginToolVersion` | — | string | — | A plugin version | No | Pins the version of the Gradle credential plugin that the task installs. Leave it empty to get the newest compatible version. |
| `gradleUserHome` | — | filePath | — | — | No | Gradle user home folder. Empty means `GRADLE_USER_HOME` when that is set, otherwise `~/.gradle`. |

## Outputs

None.

## Behaviour

1. Decide which feed URLs to configure:
   - `repositoryUrl` set: those URLs only.
   - Otherwise, the repository URLs found in the files listed in `buildFiles`.
   - Both empty: scan `settings.gradle`, `settings.gradle.kts`, `build.gradle` and
     `build.gradle.kts` in the working directory.
2. No feed URL found: the task succeeds and configures nothing.
3. Choose the token:
   - `feedConnection` set: the token of that connection.
   - Not set: TBD. The platform job token (`System.AccessToken`) does not reach outside
     feeds, so a fallback token source still has to be designed.
4. Pick the credential plugin version, first match wins:
   1. A version declared in the Gradle files.
   2. `pluginToolVersion`.
   3. The newest compatible version the agent can resolve.
   4. A fallback version built into the task.
   Which plugin the platform ships, and where it is downloaded from: TBD.
5. For the current job:
   - Stage the plugin in a temporary local Maven-style folder.
   - Write an auth file that maps each feed URL to its token.
   - Write a temporary init script into the Gradle user home folder.
   - Set the environment variables that the init script and the plugin read.
6. Running the task again in the same job adds to that set-up. An entry for a feed URL that is
   already configured is replaced.
7. When the job ends, the agent deletes the temporary files.
8. The task grants no access. The connection token must already be allowed to read or publish
   on each feed.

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

Configure one known feed URL with a pinned plugin version:

```yaml
steps:
  - task: GradleFeedAuth@1
    inputs:
      repositoryUrl: https://feeds.example.internal/maven/shared/
      feedConnection: maven-shared
      pluginToolVersion: 1.0.0
  - script: ./gradlew publish
```

## Migrating

See [task-map](../migration/task-map.md).
