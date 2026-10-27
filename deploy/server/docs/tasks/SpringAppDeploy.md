# SpringAppDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys a Java or .NET app, from a package, from source or from a container image, to a managed Spring app-hosting service. It supports blue-green releases through a staging deployment.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | TBD. Set by the provider adapter (for example a cloud CLI or SDK on the agent). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection for the deployment. |
| `Action` | — | `pickList` | `Deploy` | `Deploy`, `Set Production`, `Delete Staging Deployment` | Yes | Deploy, promote the staging deployment to production, or delete the staging deployment. |
| `SpringService` | — | `string` | — | — | Yes | Name or resource ID of the managed Spring service instance. |
| `AppName` | — | `string` | — | — | Yes | App to deploy. It must already exist. |
| `DeploymentType` | — | `pickList` | `Artifacts` | `Artifacts`, `CustomContainer` | No. Shown when `Action` = `Deploy` | Deploy a package or source (`Artifacts`), or a container image (`CustomContainer`). |
| `UseStagingDeployment` | — | `boolean` | `true` | — | No. Shown when `Action` = `Deploy` or `Action` = `Set Production` | Act on the deployment that is currently staging. Set to `false` to name `DeploymentName`. |
| `CreateNewDeployment` | — | `boolean` | `false` | — | No. Shown when `Action` = `Deploy` and `UseStagingDeployment` = `false` | Create the deployment in `DeploymentName` when it does not exist. |
| `DeploymentName` | — | `string` | — | — | No. Shown when `UseStagingDeployment` = `false` and `Action` != `Delete Staging Deployment` | Deployment to act on. Use `default` when you do not run blue-green releases. |
| `Package` | — | `filePath` | `$(System.DefaultWorkingDirectory)/**/*.jar` | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `Artifacts` | Package or folder to deploy: a `.jar` for Java, a `.zip` for .NET, or a source folder. |
| `Builder` | — | `string` | — | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `Artifacts` | Build-service builder to use, on service tiers that have one. |
| `RegistryServer` | — | `string` | `docker.io` | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | Registry that holds the image. |
| `RegistryUsername` | — | `string` | — | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | User name for the registry. |
| `RegistryPassword` | — | `string` | — | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | Password for the registry. Use a secret variable. |
| `ImageName` | — | `string` | `hello-world:v1` | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | Image name and tag. |
| `ImageCommand` | — | `string` | — | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | Command that starts the container. |
| `ImageArgs` | — | `string` | — | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | Arguments for that command. |
| `ImageLanguageFramework` | — | `pickList` | — | `springboot` | No. Shown when `Action` = `Deploy` and `DeploymentType` = `CustomContainer` | Language framework of the image. |
| `EnvironmentVariables` | — | `multiLine` | — | — | No. Shown when `Action` = `Deploy` | Environment variables, as `-key value` pairs. |
| `JvmOptions` | — | `multiLine` | — | — | No. Shown when `Action` = `Deploy` and `DeploymentType` = `Artifacts` | JVM options, such as `-Xms1024m -Xmx2048m`. |
| `RuntimeVersion` | — | `pickList` | `Java_11` | `Java_8`, `Java_11`, `Java_17`, `Java_21`, `NetCore_31` | No. Shown when `Action` = `Deploy` and `DeploymentType` = `Artifacts` | Runtime the app runs on. |
| `DotNetCoreMainEntryPath` | — | `string` | — | — | No. Shown when `RuntimeVersion` = `NetCore_31` | Path to the .NET executable, relative to the zip root. |
| `Version` | — | `string` | — | — | No. Shown when `Action` = `Deploy` | Version label of the deployment. Unchanged when empty. |

## Outputs

| Output | Description |
|---|---|
| `testEndpoint` | After `Deploy` only: private test URL of the updated deployment. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find `SpringService` and `AppName`. Pick the deployment: the staging one, or `DeploymentName`. With `CreateNewDeployment`, create it when missing.
3. For `Deploy`, upload `Package` or set the image, and apply the runtime, JVM options, environment variables and `Version`. Set `testEndpoint`.
4. For `Set Production`, route production traffic to the chosen deployment.
5. For `Delete Staging Deployment`, delete the deployment that is not serving production.

## Examples

Blue-green: deploy to staging, then promote in a later stage:

```yaml
steps:
  - task: SpringAppDeploy@1
    name: spring
    inputs:
      cloudConnection: prod-cloud
      Action: Deploy
      SpringService: contoso-spring
      AppName: orders
      UseStagingDeployment: true
      Package: $(Pipeline.Workspace)/drop/orders.jar
      RuntimeVersion: Java_21
      JvmOptions: -Xms1024m -Xmx2048m
  - script: curl --fail "$(spring.testEndpoint)/actuator/health"
  - task: SpringAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      Action: Set Production
      SpringService: contoso-spring
      AppName: orders
      UseStagingDeployment: true
```

## Migrating

See [task-map](../migration/task-map.md).
