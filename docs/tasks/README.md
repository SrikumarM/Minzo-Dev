# Task catalogue

> Status: design specification (Phase A). Not implemented yet.

This page lists every task the platform plans to ship, how a pipeline calls a task, and which
YAML shorthands turn into which task. Tier 1 tasks have their own reference page.

## Calling a task

A step calls a task by name and major version, and passes its settings under `inputs`:

```yaml
steps:
  - task: CopyFiles@1
    displayName: Stage site files
    name: stage
    inputs:
      sourceFolder: $(Build.SourcesDirectory)/site
      contents: |
        **
        !**/*.map
      targetFolder: $(Build.ArtifactStagingDirectory)/site
```

Rules:
- Every task in the catalogue starts at version `@1`. `Name@1` resolves, at compile time, to
  the highest `1.x.y` the server has. That exact version is pinned in the run's plan.
- Input names are camelCase. They match case-insensitively, so `sourceFolder` and
  `SourceFolder` are the same input.
- `$(var)` macros in input values expand on the agent just before the step runs.
- A task name the registry does not know is a compile error, with a did-you-mean suggestion.
- The step keys that every step accepts (`displayName`, `name`, `condition`,
  `continueOnError`, `enabled`, `env`, `timeoutInMinutes`, `retryCountOnTaskFailure`,
  `target`) work with every task. See [../yaml-reference.md](../yaml-reference.md).
- Secrets never reach a task's environment on their own. Map them in the step's `env:`.

### Output variables

Some tasks set output variables. Give the step a `name:` and read the output later in the same
job as `$(<stepName>.<output>)`. For example, a `DownloadSecureFile@1` step named `cert`
exposes `$(cert.secureFilePath)`.

Script steps can set their own outputs with the `##ci[task.setvariable ...;isOutput=true]`
logging command. See [../logging-commands.md](../logging-commands.md).

## Shorthands

Every YAML shorthand compiles to a task, so there is one execution path for all steps.

| Shorthand | Compiles to |
|---|---|
| `script` | `CmdLine@1` (bash on Linux, cmd on Windows) |
| `bash` | `Bash@1` |
| `pwsh` | `PowerShell@1` with `pwsh: true` |
| `powershell` | `PowerShell@1` (Windows PowerShell 5.1 on Windows, pwsh elsewhere) |
| `publish` + `artifact` | `PublishArtifact@1` |
| `download` + `artifact` + `patterns` | `DownloadArtifact@1` |
| `checkout` | native checkout (not a task) |
| `task: Name@1` + `inputs` | the named task |
| `template: steps.yml[@alias]` + `parameters` | expanded inline at compile time |

The script shorthands also accept `workingDirectory`, `failOnStderr`,
`errorActionPreference` (default `stop`) and `ignoreLASTEXITCODE`. They pass these to the task
as inputs.

## Tiers

| Tier | Meaning |
|---|---|
| T1 | Ships in v1. Each T1 task has a reference page in this folder. |
| T2 | Backlog: built when a team asks for it (deferred 2026-10-21). No page yet. Use a `script` step meanwhile. |
| T3 | Backlog: no date. Use a `script` step meanwhile. |

The tables below give the tier and purpose of each task. Inputs for T2 and T3 tasks are not
final and are not listed here.

## Catalogue

### Utility

| Task | Tier | Purpose |
|---|---|---|
| [`CmdLine@1`](CmdLine.md) | T1 | Run an inline script or script file: bash on Linux, cmd on Windows. |
| [`Bash@1`](Bash.md) | T1 | Run a bash script, inline or from a file. |
| [`PowerShell@1`](PowerShell.md) | T1 | Run a Windows PowerShell or pwsh script, inline or from a file. |
| [`Python@1`](Python.md) | T1 | Run a Python script, inline or from a file. |
| [`CopyFiles@1`](CopyFiles.md) | T1 | Copy files that match glob patterns. |
| [`DeleteFiles@1`](DeleteFiles.md) | T1 | Delete files and folders that match glob patterns. |
| [`Archive@1`](Archive.md) | T1 | Create a zip or tar archive. |
| [`Extract@1`](Extract.md) | T1 | Extract zip, tar and tar.gz archives. |
| [`FileTransform@1`](FileTransform.md) | T1 | Substitute variables into JSON/XML files and apply XDT transforms. |
| [`PublishArtifact@1`](PublishArtifact.md) | T1 | Upload a folder as an immutable run artifact. |
| [`DownloadArtifact@1`](DownloadArtifact.md) | T1 | Download artifacts from this run or another run. |
| [`DownloadSecureFile@1`](DownloadSecureFile.md) | T1 | Fetch a secure file from the library for the length of the job. |
| [`Cache@1`](Cache.md) | T1 | Restore and save a key-based cache in object storage. |
| [`Delay@1`](Delay.md) | T1 | Wait a set number of minutes (`pool: server`). |
| `DecryptFile@1` | T2 | Decrypt a file with an openssl-compatible `enc` cipher. |
| `HttpUpload@1` | T3 | Upload files to an HTTP endpoint. |
| `FtpUpload@1` | T3 | Upload files to an FTP server. |
| `GitRelease@1` | T3 | Create a release on the git host, through its connection. |
| `InstallSshKey@1` | T3 | Install an SSH key on the agent for git and ssh tooling. |
| `InstallAppleCertificate@1` | T3 | Install a code-signing certificate on a build agent. |
| `InstallProvisioningProfile@1` | T3 | Install a provisioning profile on a build agent. |
| `ImageSign@1` | T3 | Sign container images. |

### Deploy

| Task | Tier | Purpose |
|---|---|---|
| [`IISWebAppDeploy@1`](IISWebAppDeploy.md) | T1 | Deploy a zip or folder into a local IIS site or application, with a backup first. |
| [`IISWebAppManage@1`](IISWebAppManage.md) | T1 | Create, update, start, stop and restore IIS sites and app pools. |
| [`InvokeREST@1`](InvokeREST.md) | T1 | Call an HTTP endpoint with success criteria and retries, on an agent or in `pool: server`. |
| [`ManualValidation@1`](ManualValidation.md) | T1 | Pause the run until a person approves or rejects (`pool: server`). |
| `SqlDacpacDeploy@1` | T2 | Deploy a DACPAC with the local `sqlpackage` tool. |
| `MySqlScript@1` | T3 | Run a MySQL script on the target machine. |
| `Kubectl@1` | T3 | Run kubectl with a kubeconfig connection. |
| `Helm@1` | T3 | Run Helm with a kubeconfig connection. |

### Build

| Task | Tier | Purpose |
|---|---|---|
| [`Docker@1`](Docker.md) | T1 | Build, push and run images with the docker CLI. |
| [`DockerCompose@1`](DockerCompose.md) | T1 | Run Docker Compose v2 commands. |
| `DotNet@1` | T2 | Run the dotnet CLI: build, test, pack, publish, restore, run, push, custom. |
| `MSBuild@1` | T2 | Build a solution or project with MSBuild. |
| `Go@1` | T2 | Run go get, build, test or a custom command. |
| `Gradle@1` | T2 | Run Gradle through the wrapper. |
| `Maven@1` | T2 | Run Maven goals. |
| `CMake@1` | T2 | Run CMake. |
| `Ant@1` | T3 | Run Ant targets. |
| `Xcode@1` | T3 | Build and package with Xcode. |
| `AndroidSigning@1` | T3 | Sign and align Android packages. |

### Package

| Task | Tier | Purpose |
|---|---|---|
| `Npm@1` | T2 | Run npm ci, install, publish or a custom command, with a registry connection. |
| `NuGet@1` | T2 | Run NuGet restore, pack, push or a custom command, with a feed connection. |
| `PackageFeedAuth@1` | T3 | Write temporary credentials for npm, NuGet, pip, Maven, Gradle, cargo or twine feeds. |
| `CocoaPods@1` | T3 | Install CocoaPods dependencies. |

### Test

| Task | Tier | Purpose |
|---|---|---|
| `PublishTestResults@1` | T2 | Parse JUnit, NUnit, xUnit, TRX or CTest results into the run's Tests tab. |
| `PublishCodeCoverage@1` | T2 | Publish Cobertura or JaCoCo coverage. |
| `ContainerStructureTest@1` | T3 | Test the structure of a container image. |

### Tool

Tool installers put a tool version into `Agent.ToolsDirectory`. They download from the
server's externals mirror or from an upstream URL.

| Task | Tier | Purpose |
|---|---|---|
| `UseDotNet@1` | T2 | Install a .NET SDK or runtime. |
| `UseNode@1` | T2 | Install a Node.js version. |
| `UsePython@1` | T2 | Install or select a Python version. |
| `UseGo@1` | T2 | Install a Go version. |
| `UseJava@1` | T2 | Install or select a JDK. |
| `UseRuby@1` | T3 | Install a Ruby version. |
| `UseNuGet@1` | T3 | Install a NuGet CLI version. |
| `UseDocker@1` | T3 | Install a docker CLI version. |
| `UseHelm@1` | T3 | Install a Helm version. |
| `UseKubectl@1` | T3 | Install a kubectl version. |

### Tasks that run in the server

`ManualValidation@1` and `Delay@1` run only in a job with `pool: server`. `InvokeREST@1` runs
either on an agent or in a `pool: server` job. A server job uses no agent.

## Not provided (by design)

Some kinds of task have no equivalent in the catalogue. Each gap has a supported pattern.

| Kind of task | Why it is left out | What to do instead |
|---|---|---|
| Cloud-vendor tasks (cloud CLIs, web apps, functions, key vaults, cloud databases, storage copy and similar) | They tie the platform to one vendor's subscription and SDK. | Run the vendor's own CLI from a `script`, `bash` or `pwsh` step. Keep credentials in a service connection or a secret variable, and map them through `env:`. |
| Tasks that log in to a target and push work to it (remote shell commands, file copy over SSH or a remote shell, remote PowerShell sessions) | They need stored keys or passwords and inbound ports on the target. That breaks the pull model, where agents only make outbound HTTPS calls. | Install an agent on the target, add it to an environment as a `virtualMachine` resource, and run a deployment job on it. The deployment then runs locally on the target. |
| Tasks that depend on a vendor's hosted service (package feeds, test management, work items, symbol servers, code scanning) | The platform is self-hosted and has no such services. | Call your own service from a script step, or write a plugin task. |
| Integrations with third-party products | They belong outside the core. | Write a plugin task. See [../plugin-sdk.md](../plugin-sdk.md). |
| Tasks for the classic release designer only | The platform has YAML pipelines only. | Use `ManualValidation@1` for a manual pause. Use environment approvals for release gates. |
| IDE-branded build and test runners | `MSBuild@1` and `DotNet@1` cover the same work. | Use `MSBuild@1`, or `DotNet@1` with `command: test`. |
| Mobile-store and app-distribution tasks | They depend on vendor services. | Call the store's CLI from a script step. |
| Thin wrappers around JavaScript task runners, and tasks deprecated at their source | They add nothing over a script step. | Call the tool from a `script` step. |

To convert an existing pipeline, see [../migration/README.md](../migration/README.md).

## Adding tasks

Teams add their own tasks as plugins. A plugin is a bundle with a `task.yaml` manifest and a
node, pwsh or process handler. Built-in tasks use the same manifest schema, with
`execution.native: {}`. See [../plugin-sdk.md](../plugin-sdk.md).
