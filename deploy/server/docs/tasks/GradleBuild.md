# GradleBuild@1

> Status: implemented after v1, in the third Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Runs Gradle tasks through the project's Gradle wrapper. It can publish JUnit results and run
code analysis with SonarQube, Checkstyle, FindBugs, PMD or SpotBugs.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | A JDK on the agent, and a Gradle wrapper in the repository. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

The task applies no analysis plugin yet. The `sonarQubeRunAnalysis` option is not built yet: run
`CodeQualityPrepare@1` with `scannerMode: other` and the `sonar` task, with the plugin applied in
the build script. `sonarQubeRunAnalysis: true`, `checkStyleRunAnalysis`, `findBugsRunAnalysis`,
`pmdRunAnalysis` and `spotBugsAnalysis` set to `true` are compile errors, as are
`sqGradlePluginVersionChoice`, `sonarQubeGradlePluginVersion`, `spotBugsGradlePluginVersionChoice`
and `spotbugsGradlePluginVersion` ([TD-152](../tech-debt.md#register)). Apply the other plugins in
the build script instead. FindBugs does not run on current JDKs: use SpotBugs.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gradleWrapperFile` | `wrapperScript` | filePath | `gradlew` | — | Yes | Path of the Gradle wrapper script, relative to the repository root. On Windows, use `gradlew.bat`. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder Gradle runs in. When it is empty, the repository root is used. |
| `options` | — | string | — | — | No | Extra command-line options for Gradle. |
| `tasks` | — | string | `build` | — | Yes | Gradle tasks to run, separated by spaces. |
| `publishJUnitResults` | — | boolean | `true` | `true`, `false` | No | Publish the JUnit XML results that the build writes to the run. |
| `testResultsFiles` | — | filePath | `**/TEST-*.xml` | — | When `publishJUnitResults` = `true` | Result files to publish, as a path or glob pattern. |
| `testRunTitle` | — | string | — | — | No. Shown when `publishJUnitResults` = `true`. | Name of the published test run. |
| `javaHomeOption` | `javaHomeSelection` | pickList | `JDKVersion` | `JDKVersion`, `Path` | Yes | Pick the JDK by version or by path. |
| `jdkVersionOption` | `jdkVersion` | pickList | `default` | `default`, `1.17`, `1.11`, `1.10`, `1.9`, `1.8`, `1.7`, `1.6` | No. Shown when `javaHomeOption` = `JDKVersion`. | JDK version to use. `default` keeps the agent's `JAVA_HOME`. |
| `jdkDirectory` | `jdkUserInputPath` | string | — | — | When `javaHomeOption` = `Path` | JDK folder to set as `JAVA_HOME`. |
| `jdkArchitectureOption` | `jdkArchitecture` | pickList | `x64` | `x86`, `x64`, `arm64` | No. Shown when `jdkVersionOption` is not `default`. | Architecture of the JDK to pick. |
| `gradleOptions` | `gradleOpts` | string | `-Xmx1024m` | — | No | Value for `GRADLE_OPTS`, for example the JVM heap size. |
| `sonarQubeRunAnalysis` | `sqAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run a SonarQube analysis during the build. Needs a `CodeQualityPrepare@1` step earlier in the job. |
| `sqGradlePluginVersionChoice` | — | pickList | `specify` | `specify`, `build` | When `sonarQubeRunAnalysis` = `true` | Use the SonarQube scanner plugin version given here (`specify`), or the one the build script declares (`build`). |
| `sonarQubeGradlePluginVersion` | `sqGradlePluginVersion` | string | `2.6.1` | — | When `sonarQubeRunAnalysis` = `true` and `sqGradlePluginVersionChoice` = `specify` | Version of the SonarQube scanner plugin for Gradle. |
| `checkStyleRunAnalysis` | `checkstyleAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run Checkstyle with its default rules and publish the results. |
| `findBugsRunAnalysis` | `findbugsAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run FindBugs and publish the results. |
| `pmdRunAnalysis` | `pmdAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run PMD and publish the results. |
| `spotBugsAnalysis` | `spotBugsAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run SpotBugs and publish the results. |
| `spotBugsGradlePluginVersionChoice` | — | pickList | `specify` | `specify`, `build` | When `spotBugsAnalysis` = `true` | Use the SpotBugs plugin version given here (`specify`), or the one the build script declares (`build`). |
| `spotbugsGradlePluginVersion` | — | string | `4.7.0` | — | When `spotBugsAnalysis` = `true` and `spotBugsGradlePluginVersionChoice` = `specify` | Version of the SpotBugs plugin for Gradle. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task sets `JAVA_HOME` from `javaHomeOption`, and `GRADLE_OPTS` from `gradleOptions`,
   for the Gradle process only. `jdkVersionOption: '1.17'` with `jdkArchitectureOption: x64`
   reads the variable `JAVA_HOME_17_X64`, from the job's variables or the agent's environment,
   the one `InstallJava@1` sets. `default` keeps the agent's `JAVA_HOME`. A requested JDK that
   the agent does not have, or a `jdkDirectory` that does not exist, fails the task.
3. It runs `<gradleWrapperFile> <options> <tasks>` in `workingDirectory`. On Linux and macOS a
   wrapper without its executable bit runs with `sh`. A missing wrapper, or a non-zero exit
   code, fails the task.
4. With `publishJUnitResults: true`, it publishes the result files that `testResultsFiles`
   matches under `$(System.DefaultWorkingDirectory)` as one test run, also after a failed
   build. No match is a warning, not a failure.

## Examples

Build and test a Java service on JDK 17:

```yaml
steps:
  - task: GradleBuild@1
    inputs:
      gradleWrapperFile: gradlew
      tasks: clean build
      testResultsFiles: '**/TEST-*.xml'
      jdkVersionOption: '1.17'
      gradleOptions: -Xmx2048m
```

Build a project in a subfolder with a JDK at a path:

```yaml
steps:
  - task: GradleBuild@1
    inputs:
      gradleWrapperFile: services/catalog/gradlew
      workingDirectory: services/catalog
      tasks: check assemble
      javaHomeOption: Path
      jdkDirectory: /opt/jdk-17
```

## Migrating

See [task-map](../migration/task-map.md).
