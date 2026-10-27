# MsBuildRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Builds solutions or projects with MSBuild. You choose the MSBuild version, or a path to it,
plus the platform, configuration and extra arguments.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows. On Linux and macOS, an `msbuild` on the `PATH`. |
| Requirements | MSBuild, from a Build Tools install, an IDE install or a .NET SDK. |
| Automatic demands | `msbuild` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `solution` | — | filePath | `**/*.sln` | — | Yes | Solutions or projects to build, as a path or glob pattern. Each match is built in turn. |
| `msbuildLocationMethod` | — | pickList | `version` | `version`, `location` | No | Find MSBuild by version (`version`) or give its path (`location`). |
| `msbuildVersion` | — | pickList | `latest` | `latest`, `18.0`, `17.0`, `16.0`, `15.0`, `14.0`, `12.0`, `4.0` | No. Shown when `msbuildLocationMethod` = `version`. | MSBuild version to use. `latest` picks the newest installed. |
| `msbuildArchitecture` | — | pickList | `x86` | `x86`, `x64`, `arm64` | No. Shown when `msbuildLocationMethod` = `version`. | Run the 32-bit, 64-bit or ARM64 MSBuild. |
| `msbuildLocation` | — | string | — | — | No. Shown when `msbuildLocationMethod` = `location`. | Full path of `MSBuild.exe` or `msbuild`. |
| `platform` | — | string | — | — | No | Value for the `Platform` property, for example `x64` or `Any CPU`. |
| `configuration` | — | string | — | — | No | Value for the `Configuration` property, for example `Release`. |
| `msbuildArguments` | — | string | — | — | No | Extra arguments for MSBuild, such as `/p:DeployOnBuild=true`. |
| `clean` | — | boolean | `false` | `true`, `false` | No | Run the `Clean` target before the build. |
| `maximumCpuCount` | — | boolean | `false` | `true`, `false` | No | Build projects in parallel (`/m`). |
| `restoreNugetPackages` | — | boolean | `false` | `true`, `false` | No | Run a NuGet restore before the build. Prefer a separate `NuGetCli@1` or `DotNetCli@1` restore step. |
| `logProjectEvents` | — | boolean | `false` | `true`, `false` | No | Record start and end times for each project in the run's log. |
| `createLogFile` | — | boolean | `false` | `true`, `false` | No | Also write the MSBuild log to a file next to each solution or project. |
| `logFileVerbosity` | — | pickList | `normal` | `quiet`, `minimal`, `normal`, `detailed`, `diagnostic` | No. Shown when `createLogFile` = `true`. | How much detail the log file holds. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds MSBuild by `msbuildVersion` and `msbuildArchitecture`, or at
   `msbuildLocation`. When none is found, the task fails.
3. It matches `solution`. No match fails the task.
4. For each match, it runs MSBuild with `/p:Platform`, `/p:Configuration`, `/m` when chosen,
   and `msbuildArguments`. With `clean: true`, it runs the `Clean` target first.
5. MSBuild errors and warnings are reported as run issues, with their file and line.
6. A non-zero exit code fails the task.

## Examples

Build a solution in parallel for release:

```yaml
steps:
  - task: MsBuildRun@1
    inputs:
      solution: Orders.sln
      platform: Any CPU
      configuration: Release
      maximumCpuCount: true
      msbuildArguments: /p:DeployOnBuild=true /p:PublishProfile=FolderProfile
```

Use MSBuild from a fixed path:

```yaml
steps:
  - task: MsBuildRun@1
    inputs:
      solution: legacy/**/*.csproj
      msbuildLocationMethod: location
      msbuildLocation: C:\BuildTools\MSBuild\Current\Bin\MSBuild.exe
      configuration: Release
```

## Migrating

See [task-map](../migration/task-map.md).
