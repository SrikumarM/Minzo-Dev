# FunctionOnKubernetesDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Builds a function project into a container image, pushes it to a registry, and deploys it to a Kubernetes cluster with event-driven scaling.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Other connections | A `connection:registry` for the image, and a `connection:kubernetes` or the cloud connection for the cluster. |
| Automatic demands | The docker CLI and the function tools CLI (see `InstallFunctionTools@1`). Exact demand: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectionType` | — | `pickList` | `Kubernetes Service Connection` | `Cloud resource manager`, `Kubernetes Service Connection` | Yes | Reach the cluster through a Kubernetes connection, or through the cloud connection's managed cluster. |
| `dockerRegistryServiceConnection` | — | `connection:registry` | — | — | Yes | Registry connection the image is pushed to. |
| `kubernetesServiceConnection` | `kubernetesServiceEndpoint` | `connection:kubernetes` | — | — | Yes. Shown when `connectionType` = `Kubernetes Service Connection` | Kubernetes connection: a kubeconfig, a service account, or a managed cluster. |
| `cloudConnection` | `cloudConnectionEndpoint` | `connection:cloud` | — | — | Yes. Shown when `connectionType` = `Cloud resource manager` | Cloud connection that can reach the managed cluster. |
| `cloudResourceGroup` | — | `string` | — | — | Yes. Shown when `connectionType` = `Cloud resource manager` | Resource group of the managed cluster. |
| `kubernetesCluster` | — | `string` | — | — | Yes. Shown when `connectionType` = `Cloud resource manager` | Name of the managed cluster. |
| `namespace` | — | `string` | — | — | No | Kubernetes namespace to deploy into. |
| `secretName` | — | `string` | — | — | No | Existing Kubernetes secret with the function app's settings, such as its storage connection string. |
| `dockerHubNamespace` | — | `string` | — | — | No | Docker Hub namespace. Needed for a private Docker Hub repository. |
| `appName` | — | `string` | — | — | Yes | Name for the Kubernetes objects. Follow Kubernetes naming rules. |
| `functionRootDirectory` | — | `filePath` | — | — | No | Function project folder, the one with `host.json`. The image builds from here. |
| `waitForStability` | — | `boolean` | `true` | — | No | Wait until the Kubernetes objects reach their desired state. |
| `arguments` | — | `string` | — | — | No | Extra arguments for the deploy command, such as `--no-docker --service-type NodePort`. |

## Outputs

None.

## Behaviour

1. Resolve the registry connection, and the Kubernetes connection or the cloud connection. With the cloud connection, its provider adapter fetches the cluster credentials. With no adapter, that path fails before any change.
2. Build the image from `functionRootDirectory`, and push it with the registry connection.
3. Generate the Kubernetes objects for `appName`, with event-driven scaling, and apply them to `namespace`. Use `secretName` for the app settings when it is set.
4. With `waitForStability: true`, wait for the rollout. A rollout that does not finish fails the task.

## Examples

Deploy with a Kubernetes connection:

```yaml
steps:
  - task: FunctionOnKubernetesDeploy@1
    inputs:
      connectionType: Kubernetes Service Connection
      dockerRegistryServiceConnection: contoso-registry
      kubernetesServiceConnection: k8s-prod
      namespace: functions
      secretName: orders-func-settings
      appName: orders-func
      functionRootDirectory: src/OrdersFunctions
      waitForStability: true
```

## Migrating

See [task-map](../migration/task-map.md).
