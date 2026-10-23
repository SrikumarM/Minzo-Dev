# AppConfigExport@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Reads key-values from a hosted configuration store and sets them as pipeline variables for the steps that follow.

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
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection with read access to the store. |
| `ConfigStoreEndpoint` | — | `string` | — | — | Yes | Endpoint URL of the configuration store. |
| `SelectionMode` | — | `pickList` | `Default` | `Default`, `Snapshot` | No | `Default` selects key-values by key and label filters. `Snapshot` reads one snapshot. |
| `KeyFilter` | — | `string` | `*` | — | Yes. Shown when `SelectionMode` = `Default` | Key filter. `*` selects every key. |
| `Label` | — | `string` | — | — | No. Shown when `SelectionMode` = `Default` | Label to select. Empty selects key-values that have no label. |
| `SnapshotName` | — | `string` | — | — | Yes. Shown when `SelectionMode` = `Snapshot` | Snapshot to read. |
| `TrimKeyPrefix` | — | `multiLine` | — | — | No | Prefixes to cut from keys before they become variable names, one per line. |
| `SuppressWarningForOverriddenKeys` | — | `boolean` | `false` | — | No | Do not warn when a key replaces an existing variable. |
| `TreatVaultErrorsAsWarning` | — | `boolean` | `false` | — | No | Log a failure to resolve a secret-vault reference as a warning instead of failing. |

## Outputs

None declared. Each selected key-value becomes a variable named after its key, after `TrimKeyPrefix`. A value that comes from a secret-vault reference is set as a secret.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Select key-values by `KeyFilter` and `Label`, or read `SnapshotName`.
3. Resolve secret-vault references through the same connection. A failure fails the task, unless `TreatVaultErrorsAsWarning` is `true`.
4. Cut the `TrimKeyPrefix` prefixes, and set one variable per key-value. A key that replaces an existing variable logs a warning, unless `SuppressWarningForOverriddenKeys` is `true`.

## Examples

Load the production settings before a deploy step:

```yaml
steps:
  - task: AppConfigExport@1
    inputs:
      cloudConnection: prod-cloud
      ConfigStoreEndpoint: https://contoso-config.example.com
      KeyFilter: 'WebApp:*'
      Label: production
      TrimKeyPrefix: 'WebApp:'
  - script: echo "Feature level is $(FeatureLevel)"
```

Read a snapshot:

```yaml
steps:
  - task: AppConfigExport@1
    inputs:
      cloudConnection: prod-cloud
      ConfigStoreEndpoint: https://contoso-config.example.com
      SelectionMode: Snapshot
      SnapshotName: release-2026-10
```

## Migrating

See [task-map](../migration/task-map.md).
