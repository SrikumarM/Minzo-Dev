# VaultSecrets@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Downloads secrets from a cloud secret vault and sets them as secret variables, for the rest of the job or for the whole job.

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
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes | Cloud connection that can read secrets from the vault. |
| `VaultName` | — | `string` | — | — | Yes | Name of the secret vault. |
| `SecretsFilter` | — | `string` | `*` | — | Yes | Secrets to download: `*` for all, or a comma-separated list of names. |
| `RunAsPreJob` | — | `boolean` | `false` | — | No | Fetch the secrets before the job's first step, so every step in the job can use them. |

## Outputs

None declared. Each secret becomes a secret variable with the same name. Its value is masked in logs.

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. List the secrets that `SecretsFilter` selects. A named secret that does not exist fails the task.
3. Download each secret and set it as a secret variable. The value is masked from then on.
4. With `RunAsPreJob: true`, this happens before the job's first step. Otherwise it happens at this step, and only later steps see the variables.
5. Steps still map a secret into their environment through `env:`, as with any secret variable.

## Examples

Fetch two secrets and use one in a script:

```yaml
steps:
  - task: VaultSecrets@1
    inputs:
      cloudConnection: prod-cloud
      VaultName: contoso-prod-vault
      SecretsFilter: DbPassword,ApiKey
  - script: ./deploy.sh
    env:
      DB_PASSWORD: $(DbPassword)
```

## Migrating

See [task-map](../migration/task-map.md).
