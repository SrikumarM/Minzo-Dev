# HelmRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. In the backlog.

## Purpose

Runs Helm commands against a Kubernetes cluster: install, upgrade, roll back and remove
releases, and package and push charts. The task sets up the cluster and registry credentials
from connections.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | `helm` on the agent (see `InstallHelm@1`). Inputs marked Helm 2 only apply to old Helm versions with Tiller. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectionType` | — | pickList | `Cloud` | `Cloud`, `Kubernetes Service Connection`, `None` | When `command` ≠ `logout` and `command` ≠ `package` | How the task reaches the cluster: a `Cloud` connection that looks up a managed cluster, a `Kubernetes Service Connection`, or `None` to use the kubeconfig already on the agent. |
| `cloudConnection` | `cloudEndpoint` | connection:cloud | — | — | When `connectionType` = `Cloud` and `command` ≠ `logout` and `command` ≠ `package` | Cloud connection used to fetch credentials for a managed cluster. |
| `cloudResourceGroup` | — | string | — | — | When `connectionType` = `Cloud` and `command` ≠ `logout` and `command` ≠ `package` | Resource group, or the provider's equivalent, that contains the cluster. |
| `kubernetesCluster` | — | string | — | — | When `connectionType` = `Cloud` and `command` ≠ `logout` and `command` ≠ `package` | Name of the managed cluster. |
| `useClusterAdmin` | — | boolean | `false` | — | No. Shown when `connectionType` = `Cloud` and `command` ≠ `logout` and `command` ≠ `package` | Ask the provider for admin credentials instead of the default user credentials. |
| `kubernetesServiceConnection` | `kubernetesServiceEndpoint` | connection:kubernetes | — | — | When `connectionType` = `Kubernetes Service Connection` and `command` ≠ `logout` and `command` ≠ `package` | Connection that holds a kubeconfig, or a cluster URL and a token. |
| `namespace` | — | string | — | — | No. Shown when `command` ≠ `logout` and `command` ≠ `package` | Namespace passed to Helm with `--namespace`. When empty, the context's namespace applies. |
| `cloudConnectionForRegistry` | `cloudEndpointForRegistry` | connection:cloud | — | — | When `command` = `login` or `command` = `package` or `command` = `push` | Cloud connection for the registry that stores charts as OCI artifacts. |
| `cloudResourceGroupForRegistry` | — | string | — | — | When `command` = `login` or `command` = `package` or `command` = `push` | Resource group, or the provider's equivalent, that contains that registry. |
| `cloudContainerRegistry` | — | string | — | — | When `command` = `login` or `command` = `package` or `command` = `push` | Name of the cloud container registry used for `login`, `package` and `push`. |
| `command` | — | pickList | `ls` | `create`, `delete`, `expose`, `get`, `init`, `install`, `login`, `logout`, `ls`, `push`, `package`, `rollback`, `upgrade`, `uninstall` | Yes | Helm command to run. |
| `chartType` | — | pickList | `Name` | `Name`, `FilePath` | When `command` = `install` or `command` = `upgrade` | Pick the chart by repository `Name` or by `FilePath`. |
| `chartName` | — | string | — | — | When `chartType` = `Name` or `command` = `create` | Chart reference from a repository, such as `bitnami/nginx`. With `create`, the name of the new chart. |
| `chartPath` | — | filePath | — | — | When `chartType` = `FilePath` or `command` = `package` or `command` = `push` | Path to a chart folder or a packed `.tgz` chart. |
| `remoteRepo` | — | string | — | — | When `command` = `push` | Registry repository that `push` uploads the chart to. |
| `chartVersion` | `version` | string | — | — | No. Shown when `command` = `package` or `command` = `install` or `command` = `upgrade` | Chart version to install, upgrade to, or stamp on the package. |
| `releaseName` | — | string | — | — | No. Shown when `command` = `install` or `command` = `upgrade` or `command` = `rollback` or `command` = `uninstall` or `command` = `delete` | Name of the release. When empty for `install`, Helm generates one. |
| `overrideValues` | — | multiLine | — | — | No. Shown when `command` = `install` or `command` = `upgrade` | Values set on the command line, as `key1=val1,key2=val2` or one pair per line. |
| `valueFile` | — | filePath | — | — | No. Shown when `command` = `install` or `command` = `upgrade` | Values file passed with `-f`. |
| `destination` | — | filePath | `$(Build.ArtifactStagingDirectory)` | — | No. Shown when `command` = `package` | Folder where `package` writes the chart archive. |
| `canaryimage` | — | boolean | `false` | — | No. Shown when `command` = `init` | With `init`, install the canary build of Tiller (Helm 2 only). |
| `upgradetiller` | — | boolean | `true` | — | No. Shown when `command` = `init` | With `init`, upgrade Tiller when it is already installed (Helm 2 only). |
| `updatedependency` | — | boolean | `false` | — | No. Shown when `command` = `install` or `command` = `package` | Run a dependency update on the chart first. |
| `save` | — | boolean | `true` | — | No. Shown when `command` = `package` | With `package`, also save the archive to the local chart repository. |
| `install` | — | boolean | `true` | — | No. Shown when `command` = `upgrade` | With `upgrade`, install the release when it does not exist yet. |
| `recreate` | — | boolean | `false` | — | No. Shown when `command` = `upgrade` | With `upgrade`, restart the pods of changed resources. |
| `resetValues` | — | boolean | `false` | — | No. Shown when `command` = `upgrade` | With `upgrade`, drop the values of the last release and use the chart's own. |
| `force` | — | boolean | `false` | — | No. Shown when `command` = `upgrade` | With `upgrade`, replace resources by delete and recreate when an update is refused. |
| `waitForExecution` | — | boolean | `true` | — | No. Shown when `command` = `init` or `command` = `install` or `command` = `upgrade` | Wait until the release's resources are ready before the task ends. |
| `arguments` | — | string | — | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` | Extra Helm arguments. |
| `enableTls` | — | boolean | `false` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Talk to Tiller over TLS (Helm 2 only). |
| `caCert` | — | secureFile | — | — | When `enableTls` = `true` and `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Secure file with the CA certificate that signed the Tiller and client certificates. |
| `certificate` | — | secureFile | — | — | When `enableTls` = `true` and `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Secure file with the client certificate. |
| `privatekey` | — | secureFile | — | — | When `enableTls` = `true` and `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Secure file with the client key. |
| `tillernamespace` | — | string | — | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Namespace where Tiller runs (Helm 2 only). |
| `failOnStderr` | — | boolean | `false` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Fail the task when Helm writes to standard error. |
| `publishPipelineMetadata` | — | boolean | `true` | — | No. Shown when `command` ≠ `login` and `command` ≠ `logout` and `command` ≠ `package` | Attach the chart and release details to the run's deployment record. Where they are shown: TBD. |
| `chartNameForRegistry` | — | string | — | — | When `command` = `package` or `command` = `push` | Chart name to use in the registry. |
| `chartPathForRegistry` | — | filePath | — | — | When `command` = `package` or `command` = `push` | Path to the chart folder to package or push to the registry. |

## Outputs

| Output | Description |
|---|---|
| `helmExitCode` | Exit code of the Helm command. |
| `helmOutput` | Standard output of the Helm command. |

## Behaviour

1. Unless `command` is `logout` or `package`, build a temporary kubeconfig:
   - `Kubernetes Service Connection`: from `kubernetesServiceConnection`.
   - `Cloud`: from the managed cluster found through `cloudConnection` (*Cloud* tier,
     provider-pluggable).
   - `None`: use the kubeconfig that is already on the agent.
2. For `login`, `package` and `push`, log in to the registry found through
   `cloudConnectionForRegistry`.
3. Build the Helm command line from `command` and the inputs that apply to it, add
   `arguments`, and run it.
4. Set `helmExitCode` and `helmOutput`. A non-zero exit code fails the task. With
   `failOnStderr: true`, output on standard error fails it too.
5. With `publishPipelineMetadata: true`, attach the release details to the run (TBD).
6. The temporary kubeconfig is deleted in every case.

## Examples

Upgrade a release from a chart in the repo, installing it the first time:

```yaml
steps:
  - task: HelmRun@1
    inputs:
      connectionType: Kubernetes Service Connection
      kubernetesServiceConnection: prod-cluster
      namespace: orders
      command: upgrade
      chartType: FilePath
      chartPath: charts/orders
      releaseName: orders
      overrideValues: image.tag=$(Build.BuildNumber)
      install: true
      waitForExecution: true
```

## Migrating

See [task-map](../migration/task-map.md).
