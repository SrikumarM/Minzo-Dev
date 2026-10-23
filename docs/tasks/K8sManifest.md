# K8sManifest@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. In the backlog.

## Purpose

Deploys Kubernetes manifests with kubectl and waits for the rollout. It can swap in new image
tags, add pull secrets, and run a canary next to the stable workload. It also renders
manifests from a Helm chart, a Compose file or a kustomization, and patches, scales and
deletes objects.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | `kubectl` on the agent. `bake` also needs `helm`, `kompose` or `kustomize`. Whether the task downloads missing tools: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `action` | — | pickList | `deploy` | `bake`, `createSecret`, `delete`, `deploy`, `patch`, `promote`, `scale`, `reject` | No | What the task does. See [Actions](#actions). |
| `connectionType` | — | pickList | `kubernetesServiceConnection` | `cloud`, `kubernetesServiceConnection` | When `action` ≠ `bake` | How the task reaches the cluster: a `kubernetesServiceConnection` (kubeconfig or URL and token), or a `cloud` connection that looks up a managed cluster. |
| `kubernetesServiceConnection` | `kubernetesServiceEndpoint` | connection:kubernetes | — | — | When `action` ≠ `bake` and `connectionType` = `kubernetesServiceConnection` | Connection that holds a kubeconfig, or a cluster URL and a service-account token. |
| `cloudConnection` | `cloudEndpoint` | connection:cloud | — | — | When `action` ≠ `bake` and `connectionType` = `cloud` | Cloud connection used to fetch credentials for a managed cluster. |
| `cloudResourceGroup` | — | string | — | — | When `action` ≠ `bake` and `connectionType` = `cloud` | Resource group, or the provider's equivalent, that contains the managed cluster. |
| `kubernetesCluster` | — | string | — | — | When `action` ≠ `bake` and `connectionType` = `cloud` | Name of the managed cluster. |
| `useClusterAdmin` | — | boolean | `false` | — | No. Shown when `connectionType` = `cloud` | Ask the provider for admin credentials instead of the default user credentials. |
| `namespace` | — | string | — | — | No | Namespace that kubectl targets. When empty, the namespace in the manifest or the kubeconfig context applies. |
| `strategy` | — | pickList | `none` | `canary`, `none` | No. Shown when `action` = `deploy` or `action` = `promote` or `action` = `reject` | `canary` runs baseline and canary copies of each workload next to the stable one. `none` updates the workloads in place. |
| `trafficSplitMethod` | — | pickList | `pod` | `pod`, `smi` | No. Shown when `strategy` = `canary` | `pod` splits traffic by replica counts. `smi` writes a Service Mesh Interface `TrafficSplit`. |
| `percentage` | — | string | `0` | — | When `strategy` = `Canary` and `action` = `deploy` | Share of traffic, from 0 to 100, that the canary gets. With `pod`, it sets the baseline and canary replica counts. |
| `baselineAndCanaryReplicas` | — | string | `1` | — | When `strategy` = `Canary` and `action` = `deploy` and `trafficSplitMethod` = `SMI` | Replica count for each of the baseline and canary workloads when `smi` is used. |
| `manifests` | — | multiLine | — | — | When `action` = `deploy` or `action` = `promote` or `action` = `reject` | Manifest files or folders, one per line. Glob patterns are allowed. |
| `containers` | — | multiLine | — | — | No. Shown when `action` = `deploy` or `action` = `promote` or `action` = `bake` | Full image references, one per line, such as `registry.example.com/app:$(Build.BuildNumber)`. Each replaces the image with the same name in the manifests. |
| `imagePullSecrets` | — | multiLine | — | — | No. Shown when `action` = `deploy` or `action` = `promote` | Secret names, one per line, added to the `imagePullSecrets` of each workload. |
| `renderType` | — | pickList | `helm` | `helm`, `kompose`, `kustomize` | No. Shown when `action` = `bake` | Tool that renders manifests for `bake`. |
| `dockerComposeFile` | — | filePath | — | — | When `action` = `bake` and `renderType` = `kompose` | Compose file that `kompose` converts into manifests. |
| `helmChart` | — | filePath | — | — | When `action` = `bake` and `renderType` = `helm` | Chart folder or chart archive to render. |
| `releaseName` | — | string | — | — | No. Shown when `action` = `bake` and `renderType` = `helm` | Release name used when the chart is rendered. |
| `overrideFiles` | — | multiLine | — | — | No. Shown when `action` = `bake` and `renderType` = `helm` | Values files for the chart, one per line. |
| `overrides` | — | multiLine | — | — | No. Shown when `action` = `bake` and `renderType` = `helm` | Single chart values as `key:value`, one per line. |
| `kustomizationPath` | — | filePath | — | — | No. Shown when `action` = `bake` and `renderType` = `kustomize` | Folder that contains `kustomization.yaml`. |
| `resourceToPatch` | — | pickList | `file` | `file`, `name` | When `action` = `patch` | Find the object to patch from a manifest `file`, or by `name` and `kind`. |
| `resourceFileToPatch` | — | filePath | — | — | When `action` = `patch` and `resourceToPatch` = `file` | Manifest that identifies the object to patch. |
| `kind` | — | pickList | — | `deployment`, `replicaset`, `statefulset` | When `action` = `scale` or `resourceToPatch` = `name` | Kind of the object to scale, or to patch by name. |
| `name` | — | string | — | — | When `action` = `scale` or `resourceToPatch` = `name` | Name of the object to scale, or to patch by name. |
| `replicas` | — | string | — | — | When `action` = `scale` | Replica count to scale to. |
| `mergeStrategy` | — | pickList | `strategic` | `json`, `merge`, `strategic` | When `action` = `patch` | Patch type passed to `kubectl patch`. |
| `arguments` | — | string | — | — | No. Shown when `action` = `delete` | Arguments for `kubectl delete`, such as `deployment web service web`. |
| `patch` | — | multiLine | — | — | When `action` = `patch` | Patch document to apply. |
| `secretType` | — | pickList | `dockerRegistry` | `dockerRegistry`, `generic` | When `action` = `createSecret` | `dockerRegistry` builds an image pull secret from a registry connection. `generic` builds a secret from `secretArguments`. |
| `secretName` | — | string | — | — | No. Shown when `action` = `createSecret` | Name of the secret to create or replace. |
| `secretArguments` | — | string | — | — | No. Shown when `action` = `createSecret` and `secretType` = `generic` | Keys and values for a generic secret, such as `--from-literal=key=value`. |
| `dockerRegistryEndpoint` | — | connection:registry | — | — | No. Shown when `action` = `createSecret` and `secretType` = `dockerRegistry` | Registry connection whose credentials go into the pull secret. |
| `rolloutStatusTimeout` | — | string | `0` | — | No. Shown when `action` = `deploy` or `action` = `patch` or `action` = `scale` or `action` = `promote` | Seconds to wait for `kubectl rollout status`. `0` means no limit. |
| `resourceType` | — | string | `managedCluster` | — | No. Shown when `action` = `deploy` | Type of the target cluster resource, such as a managed cluster or a fleet. It is recorded with the deployment. |

### Actions

| `action` | Inputs it mainly uses | Effect |
|---|---|---|
| `deploy` | `manifests`, `containers`, `imagePullSecrets`, `strategy`, `percentage` | Applies the manifests and waits for the rollout. With `strategy: canary`, deploys baseline and canary copies instead of changing the stable workloads. |
| `promote` | `manifests`, `containers`, `strategy` | Applies the manifests to the stable workloads, then removes the baseline and canary copies. |
| `reject` | `manifests`, `strategy` | Removes the baseline and canary copies and leaves the stable workloads as they are. |
| `bake` | `renderType` and its inputs | Renders manifests and sets `manifestsBundle`. Nothing is sent to the cluster. |
| `createSecret` | `secretType`, `secretName`, `secretArguments`, `dockerRegistryEndpoint` | Creates or replaces a secret. |
| `patch` | `resourceToPatch`, `mergeStrategy`, `patch` | Patches one object. |
| `scale` | `kind`, `name`, `replicas` | Sets the replica count of one workload. |
| `delete` | `arguments` | Runs `kubectl delete` with the arguments. |

## Outputs

| Output | Description |
|---|---|
| `manifestsBundle` | Path of the folder that `bake` rendered the manifests into. Read it as `$(<stepName>.manifestsBundle)`. |

## Behaviour

1. Except for `bake`, build a temporary kubeconfig from `kubernetesServiceConnection`, or from
   the managed cluster found through `cloudConnection` (*Cloud* tier, provider-pluggable).
2. For `deploy` and `promote`, read every manifest in `manifests`, then:
   - replace each image whose name matches an entry in `containers`;
   - add `imagePullSecrets` to each workload.
3. For a canary `deploy`, create `-baseline` and `-canary` copies of each workload. With
   `pod`, `percentage` sets their replica counts. With `smi`, a `TrafficSplit` sends that share
   of traffic to the canary.
4. Apply the result with kubectl and wait up to `rolloutStatusTimeout` seconds for each
   workload's rollout. A rollout that fails or times out fails the task.
5. The other actions run their single kubectl operation and fail when kubectl fails.
6. The temporary kubeconfig is deleted in every case.

## Examples

Deploy with a new image tag and a pull secret:

```yaml
steps:
  - task: K8sManifest@1
    inputs:
      action: deploy
      connectionType: kubernetesServiceConnection
      kubernetesServiceConnection: prod-cluster
      namespace: orders
      manifests: |
        k8s/deployment.yml
        k8s/service.yml
      containers: registry.example.internal/orders-api:$(Build.BuildNumber)
      imagePullSecrets: registry-pull
      rolloutStatusTimeout: '300'
```

Render a Helm chart, then deploy the result:

```yaml
steps:
  - task: K8sManifest@1
    name: bake
    inputs:
      action: bake
      renderType: helm
      helmChart: charts/orders
      releaseName: orders
      overrides: |
        image.tag:$(Build.BuildNumber)
  - task: K8sManifest@1
    inputs:
      action: deploy
      kubernetesServiceConnection: prod-cluster
      manifests: $(bake.manifestsBundle)
```

## Migrating

See [task-map](../migration/task-map.md).
