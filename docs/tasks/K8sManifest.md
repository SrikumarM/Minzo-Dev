# K8sManifest@1

> Status: implemented after v1, in batch T3-2 (ADR 0028).

> Tier: T3. Implemented after the v1 core.

## Purpose

Deploys Kubernetes manifests with kubectl and waits for the rollout. It can swap in new image
tags, add pull secrets, and run a canary next to the stable workload. It also renders
manifests from a Helm chart, a Compose file or a kustomization, and patches, scales and
deletes objects.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | `kubectl` on the step's `PATH` (see `InstallKubectl@1`). `bake` needs `helm` for `helm`, `kompose` for `kompose`, and `kubectl` for `kustomize`, which runs `kubectl kustomize`. The task downloads none of them, and the agent reports no capability for them, so the task adds no automatic demand. |
| Pool | Agent pools. Not available in `pool: server`. |

These inputs are compile errors:

- Canary deployments are not built yet (TD-180): `strategy: canary`,
  `trafficSplitMethod`, `percentage`, `baselineAndCanaryReplicas`, and the actions `promote`
  and `reject`, which end a canary. `deploy` updates the stable workloads in place.
- This task does not take a `cloud` connection yet (TD-179;
  the error text still says "cloud connections are not built yet"):
  `connectionType: cloud`, `cloudConnection`, `cloudResourceGroup`, `kubernetesCluster` and
  `useClusterAdmin`. A managed cluster works through a `kubernetes` connection that holds its
  kubeconfig.

`kustomizationPath`, `arguments` for `delete`, and `secretName` and, for an image pull secret,
`dockerRegistryEndpoint` for `createSecret` are required: the action cannot run without them.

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
| `overrides` | — | multiLine | — | — | No. Shown when `action` = `bake` and `renderType` = `helm` | Single chart values as `key:value`, one per line. Each value stays one value: the agent escapes `\` and `,` in it, and a leading `{`, the way helm reads them, so `C:\x` reaches the chart as written and `1.0,image.repository=x` cannot set another value. A list such as `{a,b}` is therefore one text value here; put lists in `overrideFiles`. |
| `kustomizationPath` | — | filePath | — | — | When `action` = `bake` and `renderType` = `kustomize` | Folder that contains `kustomization.yaml`. |
| `resourceToPatch` | — | pickList | `file` | `file`, `name` | When `action` = `patch` | Find the object to patch from a manifest `file`, or by `name` and `kind`. |
| `resourceFileToPatch` | — | filePath | — | — | When `action` = `patch` and `resourceToPatch` = `file` | Manifest that identifies the object to patch. |
| `kind` | — | pickList | — | `deployment`, `replicaset`, `statefulset` | When `action` = `scale` or `resourceToPatch` = `name` | Kind of the object to scale, or to patch by name. |
| `name` | — | string | — | — | When `action` = `scale` or `resourceToPatch` = `name` | Name of the object to scale, or to patch by name. |
| `replicas` | — | string | — | — | When `action` = `scale` | Replica count to scale to. |
| `mergeStrategy` | — | pickList | `strategic` | `json`, `merge`, `strategic` | When `action` = `patch` | Patch type passed to `kubectl patch`. |
| `arguments` | — | string | — | — | When `action` = `delete` | Arguments for `kubectl delete`, such as `deployment web service web`. |
| `patch` | — | multiLine | — | — | When `action` = `patch` | Patch document to apply. |
| `secretType` | — | pickList | `dockerRegistry` | `dockerRegistry`, `generic` | When `action` = `createSecret` | `dockerRegistry` builds an image pull secret from a registry connection. `generic` builds a secret from `secretArguments`. |
| `secretName` | — | string | — | — | When `action` = `createSecret` | Name of the secret to create or replace. |
| `secretArguments` | — | string | — | — | No. Shown when `action` = `createSecret` and `secretType` = `generic` | Keys and values for a generic secret, such as `--from-literal=key=value`. |
| `dockerRegistryEndpoint` | — | connection:registry | — | — | When `action` = `createSecret` and `secretType` = `dockerRegistry` | Registry connection whose credentials go into the pull secret. |
| `rolloutStatusTimeout` | — | string | `0` | — | No. Shown when `action` = `deploy` or `action` = `patch` or `action` = `scale` or `action` = `promote` | How long to wait for `kubectl rollout status`: a number of seconds, or a duration with a unit, such as `2m`, passed as it is. `0` means no limit. |
| `resourceType` | — | string | `managedCluster` | — | No. Shown when `action` = `deploy` | Type of the target cluster resource, such as a managed cluster or a fleet. Accepted and not used: nothing records it yet. |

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

1. Except for `bake`, reach the cluster from `kubernetesServiceConnection`. The connection reaches the tool as a
   kubeconfig file in `Agent.TempDirectory`, readable by the agent's user only, named in
   `KUBECONFIG` and never on the command line, and deleted when the step ends. A connection
   that holds a kubeconfig is written as it is, so its current context decides the cluster. A
   connection with a token becomes a kubeconfig of the connection's URL, the token, and the CA
   certificate or `insecure-skip-tls-verify`. The masker hides the token and the credential
   values of a kubeconfig (`token`, `client-key-data`, `password`, `id-token`,
   `refresh-token`, `client-secret`) in the log.
2. For `deploy`, match each line of `manifests` under `System.DefaultWorkingDirectory`: a
   file, a folder or a glob pattern. Nothing matched fails the task. kubectl reads them with
   `kubectl create --dry-run=client -o json -f <each> [-n <namespace>]`, which asks the API
   server only which kinds exist and changes nothing. Then, in the pod spec of each Pod,
   Deployment, ReplicaSet, StatefulSet, DaemonSet, Job, ReplicationController and CronJob:
   - a container or init container whose image has the name of an entry in `containers`, a
     reference without its tag or digest, gets that entry as its image;
   - each `imagePullSecrets` entry that the pod spec does not list yet is added.
   Each image swap is logged. A `containers` entry that matches no container in the manifests
   is a warning, and the task deploys on, as the reference task does: check the warning, or
   the old image stays in place.
3. Apply the result with `kubectl apply -f <file> [-n <namespace>]`, from a JSON list in
   `Agent.TempDirectory` that is deleted afterwards, and run
   `kubectl rollout status <kind>/<name> --timeout=<rolloutStatusTimeout>` for each
   Deployment, StatefulSet and DaemonSet, in its own namespace. A plain number gets the unit
   `s`; a value with a unit, such as `2m`, goes as it is. `0` waits without a limit. A rollout
   that fails or times out fails the task.
4. The other actions run kubectl in `System.DefaultWorkingDirectory`, with
   `-n <namespace>` when it is set:
   - `createSecret`: replaces the secret, as `KubectlRun@1` does with `forceUpdate: true`: a
     pull secret from the registry connection through a temporary docker config file, or
     `kubectl create secret generic <secretName> <secretArguments>`.
   - `patch`: `kubectl patch -f <resourceFileToPatch>`, or `kubectl patch <kind> <name>`,
     with `--type <mergeStrategy> -p <patch>`. A patch by name of a deployment or
     statefulset then waits for its rollout; a patch by file does not
     (TD-182).
   - `scale`: `kubectl scale <kind>/<name> --replicas=<replicas>`, then the rollout wait,
     except for a replicaset.
   - `delete`: `kubectl delete <arguments>`.
   A non-zero exit code fails the task.
5. `bake` renders into a new folder in `Agent.TempDirectory`, which lasts until the job ends,
   and sets `manifestsBundle` to it. Nothing reaches the cluster:
   - `helm`: `helm template [<releaseName>] <helmChart> [--namespace <namespace>]`, one
     `--values` per line of `overrideFiles` and one `--set key=value` per `key:value` line of
     `overrides`, written to `manifests.yaml`.
   - `kustomize`: `kubectl kustomize <kustomizationPath>`, written to `manifests.yaml`.
   - `kompose`: `kompose convert -f <dockerComposeFile> -o <folder>`.
6. The temporary kubeconfig is deleted when the step ends.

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
