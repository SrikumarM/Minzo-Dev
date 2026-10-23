# ContainerAppDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Builds an image from source when asked, pushes it to the cloud's container registry, and creates or updates a serverless container app with it. It can also deploy an existing image, or apply a YAML configuration file.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | The docker CLI, when the task builds an image. Other demands: TBD by the provider adapter. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `workingDirectory` | `cwd` | `filePath` | — | — | No | Folder the task runs in. |
| `appSourcePath` | — | `filePath` | — | — | No | Absolute path to the source code to build into an image. Without it, give `imageToDeploy`. |
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection for the deployment. |
| `registryName` | — | `string` | — | — | No | Name of the cloud container registry that a built image is pushed to. |
| `registryUsername` | — | `string` | — | — | No | User name for the registry. A token from the connection is used when empty. |
| `registryPassword` | — | `string` | — | — | No | Password for the registry. Use a secret variable. |
| `dockerfilePath` | — | `filePath` | — | — | No | Dockerfile path inside `appSourcePath`. Without it, a root Dockerfile is used if there is one; otherwise a buildpack builds the image. |
| `imageToBuild` | — | `string` | — | — | No | Name, with registry, for the image the task builds and pushes. |
| `imageToDeploy` | — | `string` | — | — | No | Name, with registry, of an image that is already pushed. |
| `containerAppName` | — | `string` | — | — | No | Container app to create or update. Generated when empty. |
| `resourceGroup` | — | `string` | — | — | No | Resource group of the app. Generated, and created, when empty. |
| `containerAppEnvironment` | — | `string` | — | — | No | Hosting environment of the app. An existing one in the group is used, or a new one is made, when empty. |
| `runtimeStack` | — | `string` | — | — | No | Runtime for the buildpack, as `<platform>:<version>`, such as `dotnetcore:8.0`. |
| `kind` | — | `string` | — | — | No | App kind. `functionapp` runs a function app with built-in scaling. |
| `targetPort` | — | `string` | — | — | No | Port the app listens on. Defaults to 80 for Python and 8080 for other stacks. |
| `location` | — | `string` | — | — | No | Region for the app and any resources the task creates. |
| `environmentVariables` | — | `string` | — | — | No | Container environment variables, as space-separated `key=value` pairs. Prefix a value with `secretref:` to use a secret. An empty string clears them. |
| `ingress` | — | `string` | — | — | No | Ingress: `external`, `internal` or `disabled`. |
| `yamlConfigPath` | — | `filePath` | — | — | No | Path to a YAML file with the app's configuration. The resource group still comes from `resourceGroup`. |
| `disableTelemetry` | — | `boolean` | — | — | No | Turn off the provider adapter's usage telemetry for this task. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. With `appSourcePath`, build an image from the Dockerfile or with a buildpack, and push it to `registryName` as `imageToBuild`.
3. Create the resource group and the hosting environment when they are missing.
4. Create or update `containerAppName` from `yamlConfigPath`, or from the image and the other inputs.
5. A failed build, push or update fails the task.

## Examples

Build from source and deploy:

```yaml
steps:
  - task: ContainerAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appSourcePath: $(Build.SourcesDirectory)/src/api
      registryName: contosoregistry
      containerAppName: contoso-api
      resourceGroup: rg-apps-prod
      targetPort: '8080'
      ingress: external
```

Deploy an image that is already pushed:

```yaml
steps:
  - task: ContainerAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      imageToDeploy: registry.example.com/contoso/api:$(Build.BuildId)
      containerAppName: contoso-api
      resourceGroup: rg-apps-prod
      environmentVariables: ASPNETCORE_ENVIRONMENT=Production DbPassword=secretref:db-password
```

## Migrating

See [task-map](../migration/task-map.md).
