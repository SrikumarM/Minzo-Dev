# WebAppSettings@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Sets app settings, general site settings and connection strings on an app, or on one of its slots, in a managed app-hosting service. Settings are given as JSON.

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
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection for the app. |
| `appName` | — | `string` | — | — | Yes | Name of an existing app. |
| `resourceGroupName` | — | `string` | — | — | Yes | Resource group of the app. |
| `slotName` | — | `string` | `production` | — | No | Slot to change. `production` changes the app itself. |
| `appSettings` | — | `multiLine` | — | — | No | App settings as a JSON array of `{"name", "value", "slotSetting"}` objects. |
| `generalSettings` | — | `multiLine` | — | — | No | General site settings as a JSON object of site configuration properties. |
| `connectionStrings` | — | `multiLine` | — | — | No | Connection strings as a JSON array of `{"name", "value", "type", "slotSetting"}` objects. |

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Parse the three JSON inputs. Invalid JSON fails the task before any change.
3. Merge the values into the app's or slot's current settings. Settings that are not named stay as they are.
4. Mask values that come from secret variables in the log.

## Examples

Set settings and a connection string on a slot:

```yaml
steps:
  - task: WebAppSettings@1
    inputs:
      cloudConnection: prod-cloud
      appName: contoso-web
      resourceGroupName: rg-web-prod
      slotName: staging
      appSettings: |
        [
          { "name": "FeatureLevel", "value": "3", "slotSetting": true }
        ]
      generalSettings: |
        { "alwaysOn": true }
      connectionStrings: |
        [
          { "name": "Db", "value": "$(DbConnection)", "type": "SQLServer", "slotSetting": false }
        ]
```

## Migrating

See [task-map](../migration/task-map.md).
