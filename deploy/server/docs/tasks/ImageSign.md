# ImageSign@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: T3. Backlog, no date set.

## Purpose

Signs and verifies container images with the Notary Project signing CLI. One task covers three
commands: install the CLI on the agent, sign image references with a key held in a key vault, and
verify image signatures against a trust policy and trust store from the repository.

The `sign` command's only plugin reaches the key vault through a `cloud` connection. That part
needs a provider adapter, and adapters are backlog.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The `install` command puts the CLI on `PATH` for later steps. |
| Network | Outbound HTTPS to the registry, to the key vault for `sign`, and to the download source for `install`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `command` | — | pickList | `install` | `install`, `sign`, `verify` | Yes | What the task does. |
| `isCustomVersion` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `install` | Install from your own download URL instead of a released version. |
| `version` | — | string | `1.3.2` | A released version, such as `1.3.2`, `1.3` or `1` | When `command` = `install` and `isCustomVersion` = `false` | CLI version to install. |
| `url` | — | string | — | An `https` URL of a release archive | When `command` = `install` and `isCustomVersion` = `true` | Where to download a custom CLI build. |
| `checksum` | — | string | — | A SHA-256 hex digest | When `command` = `install` and `isCustomVersion` = `true` | Expected SHA-256 of the archive at `url`. |
| `artifactRefs` | — | string | — | Comma-separated references, each `<registry>/<repository>@<digest>` | No. Shown when `command` = `verify` or `sign` | Images to sign or verify. When empty, the task uses the image pushed by the last image push earlier in the job. How the agent tracks that push: TBD. |
| `trustPolicy` | — | filePath | — | — | When `command` = `verify` | Trust policy JSON file, relative to the repository. |
| `trustStore` | — | filePath | — | — | When `command` = `verify` | Trust store folder, relative to the repository. |
| `signatureFormat` | — | pickList | `cose` | `cose`, `jws` | No. Shown when (`command` = `sign` or `verify`) and `command` = `sign`, which comes down to `command` = `sign` | Envelope format of the signature. |
| `allowReferrersAPI` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `sign` or `verify` | Experimental. Store and find signatures through the registry's Referrers API. When the registry answers 404, fall back to the referrers tag schema. |
| `plugin` | — | pickList | `cloudKeyVault` | `cloudKeyVault` | When `command` = `sign` | Signing plugin. `cloudKeyVault`: the key lives in the key vault of the `cloud` connection's provider. |
| `kvPluginVersion` | — | string | `1.2.1` | A released plugin version | When `plugin` = `cloudKeyVault` and `command` = `sign` | Version of the key vault plugin to download. |
| `kvServiceConection` | — | connection:cloud | — | A `cloud` connection | No. Shown when `plugin` = `cloudKeyVault` and `command` = `sign` | Connection that gives access to the key vault. Credentials used when it is empty: TBD. |
| `keyid` | — | string | — | — | When `plugin` = `cloudKeyVault` and `command` = `sign` | Identifier of the signing key or certificate in the vault. |
| `caCertBundle` | — | filePath | — | — | No. Shown when `plugin` = `cloudKeyVault` and `command` = `sign` | Certificate chain file: the root first, then each intermediate in chain order. |
| `selfSigned` | — | boolean | `false` | `true`, `false` | No. Shown when `plugin` = `cloudKeyVault` and `command` = `sign` | The signing certificate is self-signed. |
| `timestampURL` | — | string | — | An RFC 3161 timestamp authority URL | No. Shown when `command` = `sign` | Timestamp each signature with this authority. Needs CLI 1.2.0 or later. |
| `timestampRootCert` | — | filePath | — | — | No. Shown when `command` = `sign` | Root certificate of the timestamp authority. Needs CLI 1.2.0 or later. |

## Outputs

None.

## Behaviour

1. `install`:
   - Detects the agent's OS and architecture.
   - Downloads `version` from the server's externals mirror or the upstream release, or downloads
     `url` when `isCustomVersion: true`.
   - Checks the archive against the task's built-in checksum list, or against `checksum` for a
     custom build. A mismatch fails the task.
   - Puts the CLI on `PATH` for the rest of the job.
2. `sign`:
   - Downloads plugin version `kvPluginVersion` and checks its checksum.
   - Gets vault access through `kvServiceConection` and the provider adapter.
   - Signs each reference in `artifactRefs` with `keyid`, in `signatureFormat`. It adds a
     timestamp when `timestampURL` is set.
3. `verify`:
   - Copies `trustPolicy` and `trustStore` into the CLI's configuration folder.
   - Verifies each reference in `artifactRefs`.
4. `sign` and `verify` need the CLI on `PATH`, so run `install` earlier in the job. Registry
   credentials come from an earlier registry login in the job, for example
   `ContainerImage@1` with `command: login`. Details: TBD.
5. The task fails when any reference fails to sign or verify.

## Examples

Install the CLI and sign the image pushed earlier in the job:

```yaml
steps:
  - task: ImageSign@1
    inputs:
      command: install
  - task: ImageSign@1
    inputs:
      command: sign
      artifactRefs: registry.internal/acme/orders-api@sha256:7d3e0c5a9b1f2e4d6c8a0b2d4f6e8a0c2e4f6a8b0d2f4e6a8c0b2d4f6e8a0c2e
      kvServiceConection: prod-cloud
      keyid: https://vault.example.internal/keys/image-signing/1
      timestampURL: http://timestamp.example.internal
      timestampRootCert: $(Build.SourcesDirectory)/signing/tsa-root.crt
```

Verify an image before deployment:

```yaml
steps:
  - task: ImageSign@1
    inputs:
      command: install
  - task: ImageSign@1
    inputs:
      command: verify
      artifactRefs: registry.internal/acme/orders-api@sha256:7d3e0c5a9b1f2e4d6c8a0b2d4f6e8a0c2e4f6a8b0d2f4e6a8c0b2d4f6e8a0c2e
      trustPolicy: ./signing/trust-policy.json
      trustStore: ./signing/truststore/
```

## Migrating

See [task-map](../migration/task-map.md).
