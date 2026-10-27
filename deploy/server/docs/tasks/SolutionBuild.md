# SolutionBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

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

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `solution` | — | filePath | `**\*.sln` | — | Yes | Solutions to build, as a path or glob pattern. Each match is built in turn. |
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
| `customVersion` | — | string | — | — | No | Value for `VisualStudioVersion` that replaces the one taken from `vsVersion`, for example `17.0`. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds the Visual Studio install for `vsVersion`, and its MSBuild for
   `msbuildArchitecture`. No install at all fails the task.
3. It matches `solution`. No match fails the task.
4. For each match, it runs MSBuild with `/p:VisualStudioVersion`, `/p:Platform`,
   `/p:Configuration`, `/m` when chosen, and `msbuildArgs`. With `clean: true`, it runs the
   `Clean` target first.
5. With `enableDefaultLogger: true`, errors and warnings are reported as run issues, with their
   file and line.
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
