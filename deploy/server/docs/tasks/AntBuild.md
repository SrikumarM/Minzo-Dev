# AntBuild@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs Apache Ant targets from a build file. It can publish JUnit results and collect code
coverage with Cobertura or JaCoCo.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Apache Ant and a JDK on the agent. |
| Automatic demands | `ant` |
| Pool | Agent pools. Not available in `pool: server`. |

These inputs are compile errors until the work they need exists
([TD-164](../tech-debt.md#register)):

- `codeCoverageToolOptions: Cobertura`: Cobertura does not run on current JDKs.
- `codeCoverageToolOptions: JaCoCo`, `codeCoverageClassFilesDirectories`,
  `codeCoverageClassFilter`, `codeCoverageSourceDirectories` and `codeCoverageFailIfEmpty`: the
  task does not add coverage to the build file. Add the JaCoCo Ant tasks to the build file and
  publish the report with `CoveragePublish@1`.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `buildFile` | `antBuildFile` | filePath | `build.xml` | — | Yes | Ant build file, relative to the repository root. |
| `options` | — | string | — | — | No | Extra options for Ant, such as `-Dprop=value` or `-logfile`. |
| `targets` | — | string | — | — | No | Targets to run, separated by spaces. When it is empty, the default target runs. |
| `publishJUnitResults` | — | boolean | `true` | `true`, `false` | No | Publish the JUnit XML results that the build writes to the run. |
| `testResultsFiles` | — | filePath | `**/TEST-*.xml` | — | When `publishJUnitResults` = `true` | Result files to publish, as a path or glob pattern. |
| `testRunTitle` | — | string | — | — | No. Shown when `publishJUnitResults` = `true`. | Name of the published test run. |
| `codeCoverageToolOptions` | `codeCoverageTool` | pickList | `None` | `None`, `Cobertura`, `JaCoCo` | No | Coverage tool to add to the build. |
| `codeCoverageClassFilesDirectories` | `classFilesDirectories` | string | `.` | — | When `codeCoverageToolOptions` is not `None` | Comma-separated folders with the compiled classes, relative to the build file. |
| `codeCoverageClassFilter` | `classFilter` | string | — | — | No. Shown when `codeCoverageToolOptions` is not `None`. | Comma-separated filters such as `+:com.acme.*` or `-:com.acme.gen.*`. |
| `codeCoverageSourceDirectories` | `srcDirectories` | string | — | — | No. Shown when `codeCoverageToolOptions` is not `None`. | Comma-separated source folders, relative to the build file. |
| `codeCoverageFailIfEmpty` | `failIfCoverageEmpty` | boolean | `false` | `true`, `false` | No. Shown when `codeCoverageToolOptions` is not `None`. | Fail when the build produces no coverage results. |
| `antHomeDirectory` | `antHomeUserInputPath` | string | — | — | No | Value for `ANT_HOME`. When it is empty, the agent's `ANT_HOME` is used. |
| `javaHomeOption` | `javaHomeSelection` | pickList | `JDKVersion` | `JDKVersion`, `Path` | Yes | Pick the JDK by version or by path. |
| `jdkVersionOption` | `jdkVersion` | pickList | `default` | `default`, `1.25`, `1.21`, `1.17`, `1.11`, `1.10`, `1.9`, `1.8`, `1.7`, `1.6` | No. Shown when `javaHomeOption` = `JDKVersion`. | JDK version to use. `default` keeps the agent's `JAVA_HOME`. |
| `jdkUserInputDirectory` | `jdkUserInputPath` | string | — | — | When `javaHomeOption` = `Path` | JDK folder to set as `JAVA_HOME`. |
| `jdkArchitectureOption` | `jdkArchitecture` | pickList | `x64` | `x86`, `x64`, `arm64` | No. Shown when `jdkVersionOption` is not `default`. | Architecture of the JDK to pick. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task sets `JAVA_HOME` from `javaHomeOption`, and `ANT_HOME` when `antHomeDirectory` is
   set, for the Ant process only, as `MavenBuild@1` does. `jdkVersionOption: '1.17'` with
   `jdkArchitectureOption: x64` reads the variable `JAVA_HOME_17_X64`, the one `InstallJava@1`
   sets. `default` keeps the agent's `JAVA_HOME`. A requested JDK that the agent does not have
   fails the task. `ant` comes from the step's `PATH` in both cases; `ANT_HOME` tells it where
   its libraries are.
3. It runs `ant -buildfile <buildFile> <options> <targets>` in
   `$(System.DefaultWorkingDirectory)`. `options` and `targets` are split into words at
   spaces. A missing build file, or a non-zero exit code, fails the task.
4. With `publishJUnitResults: true`, it publishes the result files that `testResultsFiles`
   matches under `$(System.DefaultWorkingDirectory)` as one test run, also after a failed
   build. No match is a warning, not a failure.

## Examples

Build and test with JDK 17, then publish the coverage report that the build file's own
JaCoCo tasks write:

```yaml
steps:
  - task: AntBuild@1
    inputs:
      buildFile: build.xml
      targets: clean test jar
      testResultsFiles: '**/TEST-*.xml'
      jdkVersionOption: '1.17'
  - task: CoveragePublish@1
    inputs:
      summaryFileLocation: build/reports/jacoco/jacoco.xml
```

## Migrating

See [task-map](../migration/task-map.md).
