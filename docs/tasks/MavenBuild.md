# MavenBuild@1

> Status: implemented after v1, in the third Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Runs Maven goals on a POM file. It can publish JUnit results, collect coverage with JaCoCo,
and run code analysis with Checkstyle, PMD or SpotBugs.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Maven and a JDK on the agent. |
| Automatic demands | `maven` |
| Pool | Agent pools. Not available in `pool: server`. |

These inputs are compile errors until the work they need exists:

- `cloudConnection`: cloud connections need a provider adapter, which is backlog.
- `codeCoverageToolOption: Cobertura`: the Cobertura Maven plugin does not run on current JDKs.
  Use `JaCoCo`.
- `codeCoverageClassFilter`, `codeCoverageClassFilesDirectories` and
  `codeCoverageSourceDirectories`: they need changes to the POM, which the task does not make
  ([TD-151](../tech-debt.md#register)). Configure the JaCoCo plugin in the POM instead.
- `mavenAuthenticateFeed: true`: the platform's package feeds are backlog. Put the credentials in
  the Maven settings.
- `sonarQubeRunAnalysis: true`, `isJacocoCoverageReportXML` and `sqMavenPluginVersionChoice`:
  the `sonarQubeRunAnalysis` option is not built yet. Run `CodeQualityPrepare@1` with
  `scannerMode: other` and the `sonar-maven-plugin` goal in `goals`.
- `findBugsRunAnalysis: true`: FindBugs does not run on current JDKs. Use `spotBugsRunAnalysis`.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | connection:cloud | — | — | No | Cloud connection that uses workload identity federation. Tests run by Maven can get cloud credentials from it without a stored secret. |
| `mavenPOMFile` | — | filePath | `pom.xml` | — | Yes | POM file, relative to the repository root. |
| `goals` | — | string | `package` | — | No | Goals to run, separated by spaces, for example `clean verify`. |
| `options` | — | string | — | — | No | Extra command-line options for Maven, such as `-B -DskipITs`. |
| `publishJUnitResults` | — | boolean | `true` | `true`, `false` | No | Publish the JUnit XML results that the build writes to the run. |
| `testResultsFiles` | — | filePath | `**/surefire-reports/TEST-*.xml` | — | When `publishJUnitResults` = `true` | Result files to publish, as a path or glob pattern. |
| `testRunTitle` | — | string | — | — | No. Shown when `publishJUnitResults` = `true`. | Name of the published test run. |
| `allowBrokenSymlinks` | `allowBrokenSymbolicLinks` | boolean | `true` | `true`, `false` | No. Shown when `publishJUnitResults` = `true`. | Keep going when the result search meets a broken symbolic link. With `false`, such a link fails the task. |
| `codeCoverageToolOption` | `codeCoverageTool` | pickList | `None` | `None`, `Cobertura`, `JaCoCo` | No | Coverage tool to add to the build. |
| `codeCoverageClassFilter` | `classFilter` | string | — | — | No. Shown when `codeCoverageToolOption` is not `None`. | Comma-separated filters such as `+:com.acme.*` or `-:com.acme.gen.*`. |
| `codeCoverageClassFilesDirectories` | `classFilesDirectories` | string | — | — | No. Shown when `codeCoverageToolOption` = `JaCoCo`. | Comma-separated folders with compiled classes, relative to the POM. Needed for multi-module JaCoCo builds. |
| `codeCoverageSourceDirectories` | `srcDirectories` | string | — | — | No. Shown when `codeCoverageToolOption` = `JaCoCo`. | Comma-separated source folders, relative to the POM. Needed for multi-module JaCoCo builds. |
| `codeCoverageFailIfEmpty` | `failIfCoverageEmpty` | boolean | `false` | `true`, `false` | No. Shown when `codeCoverageToolOption` is not `None`. | Fail when the build produces no coverage results. |
| `codeCoverageRestoreOriginalPomXml` | `restoreOriginalPomXml` | boolean | `false` | `true`, `false` | No. Shown when `codeCoverageToolOption` is not `None`. | Put the original `pom.xml` back after the task changed it for coverage. |
| `javaHomeOption` | `javaHomeSelection` | pickList | `JDKVersion` | `JDKVersion`, `Path` | Yes | Pick the JDK by version or by path. |
| `jdkVersionOption` | `jdkVersion` | pickList | `default` | `default`, `1.21`, `1.17`, `1.11`, `1.10`, `1.9`, `1.8`, `1.7`, `1.6` | No. Shown when `javaHomeOption` = `JDKVersion`. | JDK version to use. `default` keeps the agent's `JAVA_HOME`. |
| `jdkDirectory` | `jdkUserInputPath` | string | — | — | When `javaHomeOption` = `Path` | JDK folder to set as `JAVA_HOME`. |
| `jdkArchitectureOption` | `jdkArchitecture` | pickList | `x64` | `x86`, `x64`, `arm64` | No. Shown when `jdkVersionOption` is not `default`. | Architecture of the JDK to pick. |
| `mavenVersionOption` | `mavenVersionSelection` | pickList | `Default` | `Default`, `Path` | Yes | Use the agent's Maven (`Default`) or a Maven installed at a path (`Path`). |
| `mavenDirectory` | `mavenPath` | string | — | — | When `mavenVersionOption` = `Path` | Maven install folder, for example `/opt/maven`. |
| `mavenSetM2Home` | — | boolean | `false` | `true`, `false` | No. Shown when `mavenVersionOption` = `Path`. | Also set `M2_HOME` to `mavenDirectory`. |
| `mavenOptions` | `mavenOpts` | string | `-Xmx1024m` | — | No | Value for `MAVEN_OPTS`, for example the JVM heap size. |
| `mavenAuthenticateFeed` | `mavenFeedAuthenticate` | boolean | `false` | `true`, `false` | No | Add credentials for the platform's package feeds to the Maven settings. That service is backlog. |
| `effectivePomSkip` | `skipEffectivePom` | boolean | `false` | `true`, `false` | No | Read repositories from the POM instead of building the effective POM while adding feed credentials. |
| `sonarQubeRunAnalysis` | `sqAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run a SonarQube analysis during the build. Needs a `CodeQualityPrepare@1` step earlier in the job. |
| `isJacocoCoverageReportXML` | — | boolean | `false` | `true`, `false` | No. Shown when `sonarQubeRunAnalysis` = `true` and `codeCoverageToolOption` = `JaCoCo`. | Give SonarQube the JaCoCo XML reports. |
| `sqMavenPluginVersionChoice` | — | pickList | `latest` | `latest`, `pom` | When `sonarQubeRunAnalysis` = `true` | Use the newest SonarQube scanner plugin (`latest`), or the version the POM declares (`pom`). |
| `checkStyleRunAnalysis` | `checkstyleAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run Checkstyle with its default rules and publish the results. |
| `pmdRunAnalysis` | `pmdAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run PMD and publish the results. |
| `findBugsRunAnalysis` | `findbugsAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run FindBugs and publish the results. |
| `spotBugsRunAnalysis` | `spotBugsAnalysisEnabled` | boolean | `false` | `true`, `false` | No | Run SpotBugs and publish the results. |
| `spotBugsVersion` | `spotBugsMavenPluginVersion` | string | `4.5.3.0` | — | No. Shown when `spotBugsRunAnalysis` = `true`. | Version of the SpotBugs Maven plugin. |
| `spotBugsGoal` | — | pickList | `spotbugs` | `spotbugs`, `check` | No. Shown when `spotBugsRunAnalysis` = `true`. | SpotBugs goal: `spotbugs` reports, `check` also enforces. |
| `failWhenBugsFound` | `spotBugsFailWhenBugsFound`, `sbFailWhenBugsFound` | boolean | `true` | `true`, `false` | No. Shown when `spotBugsRunAnalysis` = `true` and `spotBugsGoal` = `check`. | Fail the task when `spotbugs:check` finds bugs. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task sets `JAVA_HOME` from `javaHomeOption`, and `MAVEN_OPTS` from `mavenOptions`, for
   the Maven process only. `jdkVersionOption: '1.17'` with `jdkArchitectureOption: x64` reads the
   variable `JAVA_HOME_17_X64`, from the job's variables or the agent's environment, the one
   `InstallJava@1` sets. `default` keeps the agent's `JAVA_HOME`. `mavenVersionOption: Default`
   runs `mvn` from the step's `PATH`; `Path` runs `<mavenDirectory>/bin/mvn`. A requested JDK or
   Maven that the agent does not have fails the task.
3. Coverage and analysis run as plugin goals on the command line; the task never changes the
   POM, so `codeCoverageRestoreOriginalPomXml` has nothing to restore:
   - `JaCoCo`: `org.jacoco:jacoco-maven-plugin:prepare-agent` before the goals and
     `org.jacoco:jacoco-maven-plugin:report` after them.
   - `checkStyleRunAnalysis`: `checkstyle:checkstyle` after the goals, with the plugin's default
     rules.
   - `pmdRunAnalysis`: `pmd:pmd` after the goals.
   - `spotBugsRunAnalysis`: `com.github.spotbugs:spotbugs-maven-plugin:<spotBugsVersion>:<spotBugsGoal>`
     after the goals.

   The reports stay in each module's `target` folder; they are not published to the run yet
   ([TD-151](../tech-debt.md#register)).
4. It runs `mvn -f <mavenPOMFile> <options> <goals>` with the plugin goals above, in
   `$(System.DefaultWorkingDirectory)`. `options` and `goals` are split into words at spaces. A
   non-zero exit code fails the task.
5. With `publishJUnitResults: true`, it publishes the result files that `testResultsFiles`
   matches under `$(System.DefaultWorkingDirectory)` as one test run, also after a failed
   build. No match is a warning, not a failure. A matched broken link is skipped, or fails the
   task with `allowBrokenSymlinks: false`.
6. With `codeCoverageFailIfEmpty: true`, a build that wrote no `jacoco.exec` under the POM's
   folder fails the task. With `spotBugsGoal: check`, bugs fail the build unless
   `failWhenBugsFound: false`, which adds `-Dspotbugs.failOnError=false`.
7. `effectivePomSkip` has no effect: it only matters for feed credentials, which are not
   supported yet.

## Examples

Verify a project on JDK 21 with JaCoCo coverage:

```yaml
steps:
  - task: MavenBuild@1
    inputs:
      mavenPOMFile: pom.xml
      goals: clean verify
      options: -B
      testResultsFiles: '**/surefire-reports/TEST-*.xml'
      codeCoverageToolOption: JaCoCo
      jdkVersionOption: '1.21'
```

Build with a Maven at a path and SpotBugs checks:

```yaml
steps:
  - task: MavenBuild@1
    inputs:
      mavenPOMFile: services/billing/pom.xml
      goals: package
      mavenVersionOption: Path
      mavenDirectory: /opt/maven-3.9
      spotBugsRunAnalysis: true
      spotBugsGoal: check
```

## Migrating

See [task-map](../migration/task-map.md).
