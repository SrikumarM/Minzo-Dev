# AppConfigSnapshot@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Creates a named, read-only snapshot of selected key-values in a hosted configuration store.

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
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection with write access to the store. |
| `ConfigStoreEndpoint` | — | `string` | — | — | Yes | Endpoint URL of the configuration store. |
| `SnapshotName` | — | `string` | — | — | Yes | Name of the new snapshot. |
| `CompositionType` | — | `pickList` | `key` | `key`, `key_label` | Yes | `key`: each key appears once, and the last matching filter wins. `key_label`: each key and label pair appears once. |
| `Filters` | — | `multiLine` | — | — | Yes | Key and label filters as a JSON array, for example `[{"key":"app*","label":"1.0"}]`. One to three filters. |
| `RetentionPeriod` | — | `int` | `30` | — | No | Days an archived snapshot can still be restored. Fixed when the snapshot is created. |
| `Tags` | — | `multiLine` | — | — | No | Tags for the snapshot, as a JSON object. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Check that `Filters` is a JSON array of one to three filters. Otherwise fail.
3. Create `SnapshotName` from the key-values the filters select, using `CompositionType`.
4. Set `RetentionPeriod` and `Tags` on the snapshot. A name that already exists fails the task.

## Examples

Snapshot the release configuration:

```yaml
steps:
  - task: AppConfigSnapshot@1
    inputs:
      cloudConnection: prod-cloud
      ConfigStoreEndpoint: https://contoso-config.example.com
      SnapshotName: release-$(Build.BuildNumber)
      CompositionType: key
      Filters: '[{"key":"WebApp:*","label":"production"}]'
      RetentionPeriod: '90'
      Tags: '{"build":"$(Build.BuildNumber)"}'
```

## Migrating

See [task-map](../migration/task-map.md).
