# KubectlRun@1

> Status: implemented after v1, in batch T3-2 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs one kubectl command against a Kubernetes cluster, with the credentials taken from a
connection. Before the command, it can create a pull secret and a ConfigMap.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | `kubectl` on the step's `PATH` (see `InstallKubectl@1`), or the binary that `specifyLocation` names with `versionOrLocation: location`. The task downloads no kubectl, and the agent reports no capability for it, so the task adds no automatic demand. |
| Pool | Agent pools. Not available in `pool: server`. |

These inputs are compile errors, because cloud connections are not built yet
([TD-179](../tech-debt.md#register)): `connectionType: Cloud`, `cloudEndpoint`,
`cloudResourceGroup`, `kubernetesCluster`, `useClusterAdmin`,
`containerRegistryType: Cloud Container Registry`, `cloudEndpointForSecrets` and
`cloudContainerRegistry`. `containerRegistryType` defaults to `Cloud Container Registry`, so a
step that makes a pull secret (`secretName` set, `secretType: dockerRegistry`) and leaves it out
is a compile error as well: set `containerRegistryType: Container Registry`. A managed cluster works through a `kubernetes` connection that holds
its kubeconfig. `checkLatest: true` is a compile error too: the task runs the `kubectl` on the
`PATH`, so install a version with `InstallKubectl@1` first. `versionSpec` is accepted and not
used.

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

1. Find kubectl: `specifyLocation` with `versionOrLocation: location`, else the `kubectl` on
   the step's `PATH`. Nothing is downloaded.
2. Unless `command` is `logout`, reach the cluster:
   - `Kubernetes Service Connection`: from `kubernetesServiceEndpoint`. The connection reaches the tool as a
     kubeconfig file in `Agent.TempDirectory`, readable by the agent's user only, named in
     `KUBECONFIG` and never on the command line, and deleted when the step ends. A connection
     that holds a kubeconfig is written as it is, so its current context decides the cluster. A
     connection with a token becomes a kubeconfig of the connection's URL, the token, and the CA
     certificate or `insecure-skip-tls-verify`. The masker hides the token and the credential
     values of a kubeconfig (`token`, `client-key-data`, `password`, `id-token`,
     `refresh-token`, `client-secret`) in the log. A secret that an `exec` credential plugin
     carries in its `env` list or its `args` is not masked, so a step that prints the
     kubeconfig, such as `kubectl config view --raw` after `login`, shows it. The plugin itself
     runs on the agent ([security.md](../security.md)).
   - `None`: kubectl reads the agent's own `KUBECONFIG` or `~/.kube/config`.
   - `Cloud`: a compile error ([TD-179](../tech-debt.md#register)).
3. When `secretName` is set, create the secret in `namespace`. With `forceUpdate: true` the
   task runs `kubectl delete secret <name> --ignore-not-found` first; with `false` a secret
   that exists is kept. `dockerRegistry` needs `containerRegistryType: Container Registry` and
   `dockerRegistryEndpoint`: the registry connection's user name and password go into a
   docker config file in `Agent.TempDirectory`, readable by the agent's user only, which
   `kubectl create secret generic <name> --type=kubernetes.io/dockerconfigjson
   --from-file=.dockerconfigjson=<file>` reads and the task then deletes. The password never
   appears on the command line. `generic` runs
   `kubectl create secret generic <name> <secretArguments>`.
4. When `configMapName` is set, create the ConfigMap the same way, with
   `forceUpdateConfigMap`: from `--from-file=<configMapFile>` with `useConfigMapFile: true`,
   else from `configMapArguments`.
5. Run `kubectl <command> [-n <namespace>] [-f <manifest>] [-o <outputFormat>] <arguments>`
   in `workingDirectory`. `inline` YAML is written to a temporary file first, and a
   `configuration` that is a URL goes to kubectl as it is. `-o` is left out with
   `outputFormat: none`, for `delete`, `exec`, `logs`, `rollout` and `top`, which print no
   JSON or YAML, and when `command` is empty.
6. Set `KubectlOutput` to the command's standard output, masked. A non-zero exit code fails
   the task.
7. `login` writes the kubeconfig and sets `KUBECONFIG` to it for the later steps of the job;
   the agent deletes it with `Agent.TempDirectory` when the job ends. `logout` deletes it
   earlier and clears `KUBECONFIG`. Every other command deletes its kubeconfig when it ends.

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
