# MsBuildRun@1

> Status: implemented after v1, in the third Tier 2 batch (ADR 0028).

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
| `solution` | — | filePath | `**/*.sln` | — | Yes | Solutions or projects to build, as a path or glob pattern. Each match is built in turn. When the default matches nothing, the `.slnx` solutions are built instead. |
| `msbuildLocationMethod` | — | pickList | `version` | `version`, `location` | No | Find MSBuild by version (`version`) or give its path (`location`). |
| `msbuildVersion` | — | pickList | `latest` | `latest`, `18.0`, `17.0`, `16.0`, `15.0`, `14.0`, `12.0`, `4.0` | No. Shown when `msbuildLocationMethod` = `version`. | MSBuild version to use. `latest` picks the newest installed. |
| `msbuildArchitecture` | — | pickList | `x86` | `x86`, `x64`, `arm64` | No. Shown when `msbuildLocationMethod` = `version`. | Run the 32-bit, 64-bit or ARM64 MSBuild. |
| `msbuildLocation` | — | string | — | — | No. Shown when `msbuildLocationMethod` = `location`. | Full path of `MSBuild.exe` or `msbuild`. |
| `platform` | — | string | — | — | No | Value for the `Platform` property, for example `x64` or `Any CPU`. |
| `configuration` | — | string | — | — | No | Value for the `Configuration` property, for example `Release`. The agent escapes `%`, `;` and `,` in `platform` and `configuration` (as `%25`, `%3B`, `%2C`), so each stays one property value and cannot set another property. |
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
   `msbuildLocation` (a file, or a folder that holds `MSBuild.exe` or `msbuild`):
   - On Windows, 15.0 and later come from `vswhere.exe` under
     `%ProgramFiles(x86)%\Microsoft Visual Studio\Installer`; 14.0 and 12.0 from
     `%ProgramFiles(x86)%\MSBuild\<version>\Bin`; 4.0 from the .NET Framework folder. `x64` and
     `arm64` pick the `amd64` and `arm64` folders under `Bin`, and `Framework64` for 4.0.
   - A requested version that is not installed falls back to the newest one, with a warning.
   - On Linux and macOS, the task runs `msbuild` from the step's `PATH`, whatever the version and
     architecture.

   When no MSBuild is found, the task fails.
3. It matches `solution`. No match fails the task.
4. For each match, it runs MSBuild with `/p:Platform`, `/p:Configuration`, `/m` when chosen,
   and `msbuildArguments`. With `clean: true`, it runs the `Clean` target first, in its own call.
   Every call also gets `/nologo` and `/nr:false`, so no MSBuild node outlives the step. With
   `restoreNugetPackages: true` the build call adds `/restore /p:RestorePackagesConfig=true`,
   which restores `PackageReference` and `packages.config` projects with MSBuild 16.5 or later.
   With `createLogFile: true` it adds `/fl /flp:LogFile=<file>.log;Verbosity=<logFileVerbosity>`,
   so the log sits next to the solution or project. With `logProjectEvents: true` it adds
   `/clp:PerformanceSummary`, which prints the time each project took at the end of the log.
   MSBuild runs in the folder of the matched file. The first build that fails stops the task.
5. MSBuild's error and warning lines, `file(line,col): error CODE: text`, are reported as
   run issues with their file, line and code, once each (TD-150).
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
