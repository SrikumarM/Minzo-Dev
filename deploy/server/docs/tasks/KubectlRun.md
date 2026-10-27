# KubectlRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. In the backlog.

## Purpose

Runs one kubectl command against a Kubernetes cluster, with the credentials taken from a
connection. Before the command, it can create a pull secret and a ConfigMap.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | None beyond the agent: the task downloads kubectl unless `versionOrLocation: location` points at a binary. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectionType` | — | pickList | `Kubernetes Service Connection` | `Cloud`, `Kubernetes Service Connection`, `None` | When `command` ≠ `logout` | How the task reaches the cluster: a `Cloud` connection that looks up a managed cluster, a `Kubernetes Service Connection`, or `None` to use the kubeconfig already on the agent. |
| `kubernetesServiceEndpoint` | — | connection:kubernetes | — | — | When `connectionType` = `Kubernetes Service Connection` and `command` ≠ `logout` | Connection that holds a kubeconfig, or a cluster URL and a token. |
| `cloudEndpoint` | — | connection:cloud | — | — | When `connectionType` = `Cloud` and `command` ≠ `logout` | Cloud connection used to fetch credentials for a managed cluster. |
| `cloudResourceGroup` | — | string | — | — | When `connectionType` = `Cloud` and `command` ≠ `logout` | Resource group, or the provider's equivalent, that contains the cluster. |
| `kubernetesCluster` | — | string | — | — | When `connectionType` = `Cloud` and `command` ≠ `logout` | Name of the managed cluster. |
| `useClusterAdmin` | — | boolean | `false` | — | No. Shown when `connectionType` = `Cloud` and `command` ≠ `logout` | Ask the provider for admin credentials instead of the default user credentials. |
| `namespace` | — | string | — | — | No. Shown when `command` ≠ `logout` | Namespace passed to kubectl with `-n`. When empty, the context's namespace applies. |
| `command` | — | pickList | — | `apply`, `create`, `delete`, `exec`, `expose`, `get`, `login`, `logout`, `logs`, `rollout`, `run`, `set`, `top` | No | kubectl command to run. When empty, only `arguments` are passed. |
| `useConfigurationFile` | — | boolean | `false` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Pass a manifest to the command with `-f`. |
| `configurationType` | — | pickList | `configuration` | `configuration`, `inline` | No. Shown when `useConfigurationFile` = `true` | Take the manifest from a `configuration` file or folder, or from `inline` YAML. |
| `configuration` | — | filePath | — | — | When `configurationType` = `configuration` | Manifest file, folder or URL passed with `-f`. |
| `inline` | — | multiLine | — | — | When `configurationType` = `inline` | Manifest YAML written to a temporary file and passed with `-f`. |
| `arguments` | — | string | — | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Arguments for the command, such as `deployment web --replicas=3`. |
| `secretType` | — | pickList | `dockerRegistry` | `dockerRegistry`, `generic` | When `command` ≠ `login` and `command` ≠ `logout` | `dockerRegistry` builds an image pull secret. `generic` builds a secret from `secretArguments`. |
| `secretArguments` | — | string | — | — | No. Shown when `secretType` = `generic` and `command` ≠ `login` and `command` ≠ `logout` | Keys and values for a generic secret, such as `--from-literal=key=value`. |
| `containerRegistryType` | — | pickList | `Cloud Container Registry` | `Cloud Container Registry`, `Container Registry` | When `secretType` = `dockerRegistry` and `command` ≠ `login` and `command` ≠ `logout` | Where the pull secret's credentials come from: a cloud container registry, or any registry connection. |
| `dockerRegistryEndpoint` | — | connection:registry | — | — | No. Shown when `secretType` = `dockerRegistry` and `containerRegistryType` = `Container Registry` and `command` ≠ `login` and `command` ≠ `logout` | Registry connection whose credentials go into the pull secret. |
| `cloudEndpointForSecrets` | — | connection:cloud | — | — | No. Shown when `secretType` = `dockerRegistry` and `containerRegistryType` = `Cloud Container Registry` and `command` ≠ `login` and `command` ≠ `logout` | Cloud connection that grants access to the cloud registry. |
| `cloudContainerRegistry` | — | string | — | — | No. Shown when `secretType` = `dockerRegistry` and `containerRegistryType` = `Cloud Container Registry` and `command` ≠ `login` and `command` ≠ `logout` | Name of the cloud container registry. |
| `secretName` | — | string | — | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Name of the secret to create or update before the command runs. Empty means no secret. |
| `forceUpdate` | — | boolean | `true` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Delete and recreate the secret when it already exists. |
| `configMapName` | — | string | — | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Name of the ConfigMap to create or update before the command runs. Empty means no ConfigMap. |
| `forceUpdateConfigMap` | — | boolean | `false` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Delete and recreate the ConfigMap when it already exists. |
| `useConfigMapFile` | — | boolean | `false` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Build the ConfigMap from a file or folder instead of from arguments. |
| `configMapFile` | — | filePath | — | — | When `useConfigMapFile` = `true` and `command` ≠ `login` and `command` ≠ `logout` | File or folder the ConfigMap is built from. |
| `configMapArguments` | — | string | — | — | No. Shown when `useConfigMapFile` = `false` and `command` ≠ `login` and `command` ≠ `logout` | Arguments for the ConfigMap, such as `--from-literal=key=value`. |
| `versionOrLocation` | — | pickList | `version` | `version`, `location` | No | Download a kubectl `version`, or use a binary at a `location`. |
| `versionSpec` | — | string | `1.13.2` | — | No. Shown when `versionOrLocation` = `version` | kubectl version to download. |
| `checkLatest` | — | boolean | `false` | — | No. Shown when `versionOrLocation` = `version` | Download the newest stable kubectl instead of `versionSpec`. |
| `specifyLocation` | — | filePath | — | — | When `versionOrLocation` = `location` | Full path to the kubectl binary. |
| `workingDirectory` | `cwd` | filePath | `$(System.DefaultWorkingDirectory)` | — | No | Folder that kubectl runs in. |
| `outputFormat` | — | pickList | `json` | `json`, `yaml`, `none` | No | Output format passed with `-o`. `none` passes no `-o`. |

## Outputs

| Output | Description |
|---|---|
| `KubectlOutput` | Standard output of the kubectl command. |

## Behaviour

1. Get kubectl: download `versionSpec` (or the newest with `checkLatest: true`), or use
   `specifyLocation`.
2. Unless `command` is `logout`, build a temporary kubeconfig:
   - `Kubernetes Service Connection`: from `kubernetesServiceEndpoint`.
   - `Cloud`: from the managed cluster found through `cloudEndpoint` (*Cloud* tier,
     provider-pluggable).
   - `None`: use the kubeconfig that is already on the agent.
3. When `secretName` is set, create the secret (replacing it with `forceUpdate: true`).
4. When `configMapName` is set, create the ConfigMap (replacing it with
   `forceUpdateConfigMap: true`).
5. Run `kubectl <command> <arguments>` in `workingDirectory`, adding `-n namespace`, the
   `-f` manifest when `useConfigurationFile: true`, and `-o outputFormat`.
6. Set `KubectlOutput`. A non-zero exit code fails the task.
7. The temporary kubeconfig is deleted in every case.

## Examples

Apply a folder of manifests:

```yaml
steps:
  - task: KubectlRun@1
    inputs:
      connectionType: Kubernetes Service Connection
      kubernetesServiceEndpoint: prod-cluster
      namespace: orders
      command: apply
      useConfigurationFile: true
      configurationType: configuration
      configuration: k8s/
```

## Migrating

See [task-map](../migration/task-map.md).
