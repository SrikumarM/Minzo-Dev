# CodeQualityPrepare@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Sets up a SonarQube analysis before the build. It picks the scanner, writes the project
settings, and stores the server connection for the `CodeQualityAnalyze@1` and
`CodeQualityPublish@1` steps that follow in the same job.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Outbound HTTPS from the agent to the SonarQube server. A JDK for the scanners. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SonarQube` | — | connection:code-quality | — | — | Yes | Code-quality connection with the SonarQube server URL and token. |
| `scannerMode` | — | pickList | `dotnet` | `dotnet`, `cli`, `other` | Yes | How the analysis runs. `dotnet` wraps a .NET build: put this step before the build and `CodeQualityAnalyze@1` after it. `cli` runs the standalone scanner. `other` leaves the scan to the Maven or Gradle task, with its SonarQube option on. |
| `msBuildVersion` | `dotnetScannerVersion` | string | — | — | No. Shown when `scannerMode` = `dotnet`. | Version of the .NET scanner. When it is empty, the version bundled with the task is used. |
| `cliVersion` | `cliScannerVersion` | string | — | — | No. Shown when `scannerMode` = `cli`. | Version of the standalone scanner. When it is empty, the version bundled with the task is used. |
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
2. The task checks that the server in `SonarQube` answers. An unreachable server or a rejected
   token fails the task.
3. It stores the server URL, token and project settings for later steps in the job. The token
   is a secret and is masked in the log.
4. With `scannerMode: dotnet`, it downloads the .NET scanner and runs its `begin` step.
5. With `scannerMode: cli`, it downloads the standalone scanner for `CodeQualityAnalyze@1`.
6. With `scannerMode: other`, it only passes the settings to the Maven or Gradle step.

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

## Migrating

See [task-map](../migration/task-map.md).
