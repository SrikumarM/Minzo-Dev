# AntBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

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
   set. A requested JDK that the agent does not have fails the task.
3. When a coverage tool is chosen, it adds the instrumentation to the build file before the
   run and restores the file afterwards.
4. It runs `ant -buildfile <buildFile> <options> <targets>`. A non-zero exit code fails the
   task.
5. With `publishJUnitResults: true`, it publishes the matched result files. No match is a
   warning, not a failure.
6. With `codeCoverageFailIfEmpty: true`, missing coverage results fail the task.

## Examples

Build and test with JaCoCo coverage:

```yaml
steps:
  - task: AntBuild@1
    inputs:
      buildFile: build.xml
      targets: clean test jar
      testResultsFiles: '**/TEST-*.xml'
      codeCoverageToolOptions: JaCoCo
      codeCoverageClassFilesDirectories: build/classes
      codeCoverageSourceDirectories: src
      jdkVersionOption: '1.17'
```

## Migrating

See [task-map](../migration/task-map.md).
