# EdgeModules@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.

> The cloud provider is chosen by the provider adapter of the `cloud` connection. Provider
> adapters are backlog.

## Purpose

Builds and pushes the module images of an IoT Edge solution, writes the deployment manifest,
and deploys that manifest to one device or to a group of devices through the provider's IoT
hub.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | The docker CLI with a reachable docker engine, for building and pushing. Python with the IoT Edge dev tool, for generating manifests. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `action` | — | pickList | `Build module images` | `Build module images`, `Push module images`, `Generate deployment manifest`, `Deploy to IoT Edge devices` | Yes | Step of the edge workflow to run. `Build module images` only builds, which also checks that the modules compile. |
| `deploymentFilePath` | — | filePath | `$(System.DefaultWorkingDirectory)/config/deployment.json` | — | When `action` = `Deploy to IoT Edge devices` | Deployment manifest to deploy. In a deployment job, point it at the manifest inside the downloaded artifact. |
| `cloudConnection` | `connectedServiceNameARM` | connection:cloud | — | — | When `action` = `Deploy to IoT Edge devices` | Cloud connection for the account that holds the IoT hub. |
| `iothubname` | — | string | — | — | When `action` = `Deploy to IoT Edge devices` | Name of the IoT hub to deploy through. |
| `deviceOption` | — | pickList | — | `Single Device`, `Multiple Devices` | When `action` = `Deploy to IoT Edge devices` | Deploy to one device by ID, or to every device that matches a target condition. |
| `deviceId` | — | string | — | — | When `deviceOption` = `Single Device` | ID of the target device. |
| `targetcondition` | — | string | — | — | When `deviceOption` = `Multiple Devices` | Tag condition that selects the devices, for example `tags.environment='test'`. Do not use double quotes. |
| `containerregistrytype` | — | pickList | `Cloud Container Registry` | `Cloud Container Registry`, `Generic Container Registry` | When `action` = `Push module images` | Registry to push to: the provider's own registry, through the cloud connection, or any other registry. |
| `dockerRegistryConnection` | `dockerRegistryEndpoint` | connection:registry | — | — | When `containerregistrytype` = `Generic Container Registry` | Registry connection used to build and push, for `Generic Container Registry`. |
| `registryCloudConnection` | — | connection:cloud | — | — | No. Shown when `containerregistrytype` = `Cloud Container Registry`. | Cloud connection for the account that holds the provider's registry. |
| `cloudContainerRegistry` | — | string | — | — | When `containerregistrytype` = `Cloud Container Registry` | Provider registry to push to, as JSON, for example `{"loginServer": "registry.example.com"}`. |
| `templateFilePath` | — | filePath | `deployment.template.json` | — | When `action` = `Build module images`, `Push module images` or `Generate deployment manifest` | The solution's `.template.json` file, which lists the modules and routes. The name must end in `.template.json`. |
| `defaultPlatform` | — | pickList | `amd64` | `amd64`, `windows-amd64`, `arm32v7`, `arm64v8` | When `action` = `Build module images`, `Push module images` or `Generate deployment manifest` | Platform for modules whose platform the template does not set. |
| `fillRegistryCredential` | — | pickList | `true` | `true`, `false` | When `action` = `Push module images` | Write the registry credentials into the generated manifest. |
| `deploymentManifestOutputPath` | — | filePath | `$(System.DefaultWorkingDirectory)/config/deployment.json` | — | When `action` = `Generate deployment manifest` | Where to write the generated deployment manifest. |
| `validateGeneratedDeploymentManifest` | — | pickList | `false` | `true`, `false` | When `action` = `Generate deployment manifest` | Check the generated manifest against its schema, and fail when it is invalid. |
| `deploymentid` | — | string | `$(System.TeamProject)-devops-deployment` | — | When `action` = `Deploy to IoT Edge devices` | Deployment ID on the hub. An existing deployment with this ID is replaced. Up to 128 lowercase letters, digits and the characters `-:+%_#*?!(),=@;'`. |
| `priority` | — | string | `0` | — | When `action` = `Deploy to IoT Edge devices` | Whole number that settles conflicts. A device follows the matching deployment with the highest priority, and the newest one on a tie. |
| `bypassModules` | — | string | — | — | No. Shown when `action` = `Push module images`. | Comma-separated modules to skip when pushing. |

## Outputs

| Output | Description |
|---|---|
| `DEPLOYMENT_FILE_PATH` | Path of the generated deployment manifest. Read it as `$(<stepName>.DEPLOYMENT_FILE_PATH)`. |

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. `Build module images` reads `templateFilePath` and runs `docker build` for each module. A
   build that fails fails the task.
3. `Push module images` logs in to the chosen registry and pushes each module, except those in
   `bypassModules`. The password goes in through stdin, never on the command line.
4. `Generate deployment manifest` expands the template into `deploymentManifestOutputPath`
   and sets `DEPLOYMENT_FILE_PATH`. With `validateGeneratedDeploymentManifest: true`, a
   manifest that fails the schema check fails the task.
5. `Deploy to IoT Edge devices` asks the cloud connection's provider adapter to create or
   replace deployment `deploymentid` on `iothubname`, for `deviceId` or `targetcondition`. An
   error from the provider fails the task.
6. Output lines go through the secret masker before they reach the log.

## Examples

Build, push and generate the manifest in CI:

```yaml
steps:
  - task: EdgeModules@1
    displayName: Build modules
    inputs:
      action: Build module images
      templateFilePath: deployment.template.json
      defaultPlatform: arm64v8
  - task: EdgeModules@1
    displayName: Push modules
    inputs:
      action: Push module images
      containerregistrytype: Generic Container Registry
      dockerRegistryConnection: internal-registry
      templateFilePath: deployment.template.json
      defaultPlatform: arm64v8
  - task: EdgeModules@1
    displayName: Generate manifest
    name: manifest
    inputs:
      action: Generate deployment manifest
      templateFilePath: deployment.template.json
      defaultPlatform: arm64v8
      deploymentManifestOutputPath: $(Build.ArtifactStagingDirectory)/deployment.json
```

Deploy to every test device on a tag:

```yaml
steps:
  - task: EdgeModules@1
    inputs:
      action: Deploy to IoT Edge devices
      deploymentFilePath: $(Pipeline.Workspace)/drop/deployment.json
      cloudConnection: edge-cloud
      iothubname: factory-hub
      deviceOption: Multiple Devices
      targetcondition: tags.environment='test'
      deploymentid: line-sensors-$(Build.BuildId)
      priority: '10'
```

## Migrating

See [task-map](../migration/task-map.md).
