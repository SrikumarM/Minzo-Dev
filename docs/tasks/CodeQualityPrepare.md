# CodeQualityPrepare@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Sets up a SonarQube analysis before the build. It picks the scanner, writes the project
settings, and stores the server connection for the `CodeQualityAnalyze@1` and
`CodeQualityPublish@1` steps that follow in the same job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Outbound HTTPS from the agent to the SonarQube server. With `scannerMode: dotnet`, `dotnet` on the step's `PATH` (see `InstallDotNet@1`) and a JDK for the analysis. With `cli`, a JDK for `CodeQualityAnalyze@1`. The agent downloads the scanners from `binaries.sonarsource.com` (standalone scanner) and from the .NET scanner's GitHub releases. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

Differences from the reference task:

- The server connection is a `generic` connection: the SonarQube server URL and a token (a user
  token, or a project or global analysis token), or a user name and password for servers that
  still take them. The reference uses a connection kind of its own; this platform has none.
- With `scannerMode: other`, the task sets the environment variables `SONARQUBE_SCANNER_PARAMS`
  (the server URL, credentials, `extraProperties` and the report file, as JSON) and, with a
  token, `SONAR_TOKEN` for the later steps of the job, which the SonarQube Maven and Gradle
  plugins read. The `sonarQubeRunAnalysis` option of `MavenBuild@1` and `GradleBuild@1` is not
  built yet, so run the plugin's goal or task yourself, such as goal
  `org.sonarsource.scanner.maven:sonar-maven-plugin:sonar` in `MavenBuild@1`, or task `sonar` in
  `GradleBuild@1` with the plugin applied in the build script. Those later steps can read the
  token in their environment.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SonarQube` | — | connection:generic | — | — | Yes | Generic connection with the SonarQube server URL and a token, or a user name and password. |
| `scannerMode` | — | pickList | `dotnet` | `dotnet`, `cli`, `other` | Yes | How the analysis runs. `dotnet` wraps a .NET build: put this step before the build and `CodeQualityAnalyze@1` after it. `cli` runs the standalone scanner. `other` sets `SONARQUBE_SCANNER_PARAMS` for a later Maven or Gradle step that runs the SonarQube plugin goal or task. |
| `msBuildVersion` | `dotnetScannerVersion` | string | — | — | No. Shown when `scannerMode` = `dotnet`. | Version of the .NET scanner, such as `11.2.1.137242`. When it is empty, the bundled version, `11.2.1.137242`, is used. |
| `cliVersion` | `cliScannerVersion` | string | — | — | No. Shown when `scannerMode` = `cli`. | Version of the standalone scanner, such as `8.1.0.6389`. When it is empty, the bundled version, `8.1.0.6389`, is used. |
| `configMode` | — | pickList | `file` | `file`, `manual` | When `scannerMode` = `cli` | Read the settings from a properties file in the repository (`file`), or give them here (`manual`). |
| `configFile` | — | string | `sonar-project.properties` | — | No. Shown when `scannerMode` = `cli` and `configMode` = `file`. | Properties file with the scanner settings. |
| `cliProjectKey` | — | string | — | — | When `scannerMode` = `cli` and `configMode` = `manual` | Unique project key on the server (`sonar.projectKey`). |
| `projectKey` | — | string | — | — | When `scannerMode` = `dotnet` | Unique project key on the server (`sonar.projectKey`). |
| `cliProjectName` | — | string | — | — | No. Shown when `scannerMode` = `cli` and `configMode` = `manual`. | Project name shown on the server (`sonar.projectName`). |
| `projectName` | — | string | — | — | No. Shown when `scannerMode` = `dotnet`. | Project name shown on the server (`sonar.projectName`). |
| `cliProjectVersion` | — | string | `1.0` | — | No. Shown when `scannerMode` = `cli` and `configMode` = `manual`. | Project version (`sonar.projectVersion`). |
| `projectVersion` | — | string | `1.0` | — | No. Shown when `scannerMode` = `dotnet`. | Project version (`sonar.projectVersion`). |
| `cliSources` | — | string | `.` | — | When `scannerMode` = `cli` and `configMode` = `manual` | Root folder of the sources (`sonar.sources`). |
| `extraProperties` | — | multiLine | `# Additional properties that will be passed to the scanner, \n# Put one key=value per line, example:\n# sonar.exclusions=**/*.bin` | — | No | More scanner properties, one `key=value` per line. Lines that start with `#` are ignored. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task checks that the server in `SonarQube` answers, with
   `GET /api/authentication/validate`. An unreachable server or a rejected token fails the task.
3. It stores the server URL, credentials and project settings for later steps in the job. The
   scanners get them in the environment variable `SONARQUBE_SCANNER_PARAMS` (and the token in
   `SONAR_TOKEN`), never on a command line. The token and password are secrets and are masked in
   the log. Each analysis writes its `report-task.txt` to a file of its own in
   `Agent.TempDirectory` (`sonar.scanner.metadataFilePath`), where `CodeQualityPublish@1` finds
   it. A second `CodeQualityPrepare@1` in the job replaces the settings for the steps after it;
   `CodeQualityPublish@1` still finds the analyses of both.
4. With `scannerMode: dotnet`, it puts the .NET scanner (the build for .NET, which `dotnet` runs
   on Linux, macOS and Windows) in the agent's tool cache and runs its `begin` step in
   `System.DefaultWorkingDirectory`, with `/k:` `projectKey`, `/n:` `projectName` when set, and
   `/v:` `projectVersion`. The download of the bundled version is checked against its known
   sha256; another version is downloaded without a check, with a warning
   ([TD-196](../tech-debt.md#register)). A non-zero exit code fails the task.
5. With `scannerMode: cli`, it puts the standalone scanner (the build without a Java runtime) in
   the tool cache for `CodeQualityAnalyze@1`, checked against the sha256 published next to it.
   With `configMode: manual` the project inputs become `sonar.projectKey`, `sonar.projectName`,
   `sonar.projectVersion` and `sonar.sources`; with `file`, the scanner reads `configFile`
   (`project.settings`).
6. With `scannerMode: other`, it only passes the settings to the Maven or Gradle step, through
   the job's environment (see the differences above).

`extraProperties` win over the settings the task writes. A line that is not `key=value` fails the
task.

## Examples

Analyze a .NET solution:

```yaml
steps:
  - task: CodeQualityPrepare@1
    inputs:
      SonarQube: sonarqube-main
      scannerMode: dotnet
      projectKey: acme_orders
      projectName: Orders
      extraProperties: |
        sonar.exclusions=**/Migrations/**
  - task: DotNetCli@1
    inputs:
      command: build
      projects: Orders.sln
  - task: CodeQualityAnalyze@1
  - task: CodeQualityPublish@1
```

Analyze with the standalone scanner and manual settings:

```yaml
steps:
  - task: CodeQualityPrepare@1
    inputs:
      SonarQube: sonarqube-main
      scannerMode: cli
      configMode: manual
      cliProjectKey: acme_web
      cliSources: src
  - task: CodeQualityAnalyze@1
    inputs:
      jdkversion: JAVA_HOME
```

Analyze a Maven project with the SonarQube Maven plugin:

```yaml
steps:
  - task: CodeQualityPrepare@1
    inputs:
      SonarQube: sonarqube-main
      scannerMode: other
      extraProperties: |
        sonar.projectKey=acme_api
  - task: MavenBuild@1
    inputs:
      goals: verify org.sonarsource.scanner.maven:sonar-maven-plugin:sonar
  - task: CodeQualityPublish@1
```

## Migrating

See [task-map](../migration/task-map.md).
