# SolutionBuild@1

> Status: implemented after v1, in the third Tier 2 batch (ADR 0028).

> Tier: T2. Implemented after the v1 core.

## Purpose

Builds solutions with the MSBuild that ships with a chosen Visual Studio version, and sets the
`VisualStudioVersion` property to match. Use `MsBuildRun@1` when you do not need a specific
Visual Studio install.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Windows only |
| Requirements | Visual Studio, or its Build Tools, on the agent. |
| Automatic demands | `msbuild`, `visualstudio` |
| Pool | Agent pools. Not available in `pool: server`. |

`vsVersion: '11.0'` is a compile error: Visual Studio 2012 is not detected. Use `MsBuildRun@1`
with `msbuildVersion: '4.0'` and `/p:VisualStudioVersion=11.0` instead.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `solution` | — | filePath | `**\*.sln` | — | Yes | Solutions to build, as a path or glob pattern. Each match is built in turn. When the default matches nothing, the `.slnx` solutions are built instead. |
| `vsVersion` | — | pickList | `latest` | `latest`, `18.0`, `17.0`, `16.0`, `15.0`, `14.0`, `12.0`, `11.0` | No | Visual Studio version whose MSBuild is used. `latest` picks the newest installed. When the requested version is missing, the task falls back to the newest one and warns. |
| `msbuildArgs` | — | string | — | — | No | Extra arguments for MSBuild. |
| `platform` | — | string | — | — | No | Value for the `Platform` property, for example `x64` or `Any CPU`. |
| `configuration` | — | string | — | — | No | Value for the `Configuration` property, for example `Release`. |
| `clean` | — | boolean | `false` | `true`, `false` | No | Run the `Clean` target before the build. |
| `maximumCpuCount` | — | boolean | `false` | `true`, `false` | No | Build projects in parallel (`/m`). |
| `restoreNugetPackages` | — | boolean | `false` | `true`, `false` | No | Run a NuGet restore before the build. Prefer a separate `NuGetCli@1` or `DotNetCli@1` restore step. |
| `msbuildArchitecture` | — | pickList | `x86` | `x86`, `x64`, `arm64` | No | Run the 32-bit, 64-bit or ARM64 MSBuild. |
| `logProjectEvents` | — | boolean | `true` | `true`, `false` | No | Record start and end times for each project in the run's log. |
| `createLogFile` | — | boolean | `false` | `true`, `false` | No | Also write the MSBuild log to a file next to each solution. |
| `logFileVerbosity` | — | pickList | `normal` | `quiet`, `minimal`, `normal`, `detailed`, `diagnostic` | No. Shown when `createLogFile` = `true`. | How much detail the log file holds. |
| `enableDefaultLogger` | — | boolean | `true` | `true`, `false` | No | Attach the agent's MSBuild logger, which turns errors and warnings into run issues. |
| `customVersion` | — | string | — | — | No | Value for `VisualStudioVersion` that replaces the one taken from `vsVersion`, for example `17.0`. The agent escapes `%`, `;` and `,` in `platform`, `configuration` and `customVersion` (as `%25`, `%3B`, `%2C`), so each stays one property value and cannot set another property. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds the Visual Studio install for `vsVersion`, and its MSBuild for
   `msbuildArchitecture`, the way `MsBuildRun@1` finds a version: 15.0 and later through
   `vswhere.exe`, 14.0 and 12.0 in `%ProgramFiles(x86)%\MSBuild`. A missing version falls back to
   the newest install with a warning. No install at all, or only the .NET Framework's MSBuild,
   fails the task, as does a Linux or macOS agent.
3. It matches `solution`. No match fails the task.
4. For each match, it runs MSBuild with `/p:VisualStudioVersion`, `/p:Platform`,
   `/p:Configuration`, `/m` when chosen, and `msbuildArgs`. `VisualStudioVersion` is
   `customVersion`, else the major version of the install found, such as `17.0`. With
   `clean: true`, it runs the `Clean` target first, in its own call.
   Every call also gets `/nologo` and `/nr:false`, so no MSBuild node outlives the step. With
   `restoreNugetPackages: true` the build call adds `/restore /p:RestorePackagesConfig=true`,
   which restores `PackageReference` and `packages.config` projects with MSBuild 16.5 or later.
   With `createLogFile: true` it adds `/fl /flp:LogFile=<file>.log;Verbosity=<logFileVerbosity>`,
   so the log sits next to the solution or project. With `logProjectEvents: true` it adds
   `/clp:PerformanceSummary`, which prints the time each project took at the end of the log.
   MSBuild runs in the folder of the matched file. The first build that fails stops the task.
5. With `enableDefaultLogger: true`, MSBuild's error and warning lines,
   `file(line,col): error CODE: text`, are reported as run issues with their file, line and
   code, once each (TD-150).
6. A non-zero exit code fails the task.

## Examples

Build a desktop solution with a set IDE version:

```yaml
steps:
  - task: SolutionBuild@1
    inputs:
      solution: Desktop/Acme.Desktop.sln
      vsVersion: '17.0'
      platform: x64
      configuration: Release
      maximumCpuCount: true
```

## Migrating

See [task-map](../migration/task-map.md).
