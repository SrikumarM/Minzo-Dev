# AppConfigImport@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Imports settings from a JSON, YAML or properties file into a hosted configuration store, with an optional prefix, label, content type and tags.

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
| `ConfigurationFile` | — | `filePath` | — | — | Yes | Path to the file to import: YAML, JSON or `.properties`. |
| `UseFilePathExtension` | — | `boolean` | `true` | — | No | Work out the file format from the file extension. |
| `FileFormat` | — | `pickList` | — | `json`, `yaml`, `properties` | No. Shown when `UseFilePathExtension` = `false` | File format, when the extension is not used. |
| `FileContentProfile` | — | `pickList` | `appconfig/default` | `appconfig/default`, `appconfig/kvset` | No | Layout of the file. `appconfig/default` is a plain settings file. `appconfig/kvset` is a list of key-value records that carry their own label, content type and tags. |
| `Separator` | — | `pickList` | — | `.`, `/`, `:`, `;`, `,`, `-`, `_`, `__` | No. Shown when `FileContentProfile` = `appconfig/default` | Character that joins nested JSON or YAML keys into flat keys. Needed when `Depth` is above 1. |
| `Depth` | — | `string` | — | — | No. Shown when `FileContentProfile` = `appconfig/default` | How many levels of nested JSON or YAML to flatten. |
| `Prefix` | — | `string` | — | — | No. Shown when `FileContentProfile` = `appconfig/default` | Text added to the front of every imported key. |
| `Label` | — | `string` | — | — | No. Shown when `FileContentProfile` = `appconfig/default` | Label set on every imported key-value. |
| `ContentType` | — | `string` | — | — | No. Shown when `FileContentProfile` = `appconfig/default` | Content type set on every imported key-value. |
| `Tags` | — | `multiLine` | — | — | No. Shown when `FileContentProfile` = `appconfig/default` | Tags for every imported key-value, as a JSON object. |
| `ExcludeFeatureFlags` | — | `boolean` | `false` | — | No. Shown when `FileContentProfile` = `appconfig/default` | Skip the feature flags in the file. |
| `Strict` | — | `boolean` | `false` | — | No | Delete store key-values that are missing from the file. With the default profile, only keys with the same prefix and label count. |
| `DryRun` | — | `boolean` | `false` | — | No | Print the changes and make none. |
| `ImportMode` | — | `pickList` | `Ignore-Match` | `All`, `Ignore-Match` | No | `Ignore-Match` writes only settings that differ from the store. `All` writes every setting. |

The `appconfig/...` profile values name file layouts, not a product. They are kept as they are, so existing files still parse.

## Outputs

None.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Read `ConfigurationFile` in the format from its extension or `FileFormat`, and the layout from `FileContentProfile`.
3. With the default profile, flatten nested keys to `Depth` with `Separator`, then add `Prefix`, `Label`, `ContentType` and `Tags`.
4. Compare with the store. With `ImportMode: Ignore-Match`, skip settings that already match.
5. With `Strict: true`, delete store key-values that are not in the file.
6. With `DryRun: true`, log the planned changes and stop. Otherwise write them.

## Examples

Import app settings with a label:

```yaml
steps:
  - task: AppConfigImport@1
    inputs:
      cloudConnection: prod-cloud
      ConfigStoreEndpoint: https://contoso-config.example.com
      ConfigurationFile: config/appsettings.production.json
      Separator: ':'
      Depth: '3'
      Prefix: 'WebApp:'
      Label: production
```

Preview a strict import:

```yaml
steps:
  - task: AppConfigImport@1
    inputs:
      cloudConnection: prod-cloud
      ConfigStoreEndpoint: https://contoso-config.example.com
      ConfigurationFile: config/settings.yaml
      Strict: true
      DryRun: true
```

## Migrating

See [task-map](../migration/task-map.md).
