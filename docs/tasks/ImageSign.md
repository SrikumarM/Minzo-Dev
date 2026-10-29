# ImageSign@1

> Status: implemented after v1, in batch T3-5 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Signs and verifies container images with the Notary Project signing CLI, `notation`. One task
covers three commands: install the CLI on the agent, sign image references with a key held in a
key vault, and verify image signatures against a trust policy and trust store from the
repository.

The `sign` command's only plugin reaches the key vault through a `cloud` connection. That part
needs a provider adapter, and adapters are backlog, so `command: sign` is a compile error
([TD-200](../tech-debt.md#register)). `install` and `verify` work.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The `install` command puts the CLI on `PATH` for later steps. `verify` needs `notation` on the step's `PATH`. |
| Network | Outbound HTTPS to the registry for `verify`, and to the download source for `install`. |
| Pool | Agent pools. Not available in `pool: server`. |

These inputs are compile errors, because cloud connections are not built yet
([TD-200](../tech-debt.md#register)):

- `plugin: cloudKeyVault`, its only value. `plugin` defaults to `cloudKeyVault` when
  `command: sign`, so `command: sign` fails to compile whether `plugin` is set or left out.
- `kvServiceConection`, a `connection:cloud` input.

The other sign inputs (`signatureFormat`, `kvPluginVersion`, `keyid`, `caCertBundle`,
`selfSigned`, `timestampURL`, `timestampRootCert`) are accepted and unused until `sign` works.

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `command` | — | pickList | `install` | `install`, `sign`, `verify` | Yes | What the task does. `sign` is a compile error. |
| `isCustomVersion` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `install` | Install from your own download URL instead of a released version. |
| `version` | — | string | `1.3.2` | A released version, such as `1.3.2`, `1.3` or `1`, with or without a leading `v` | When `command` = `install` and `isCustomVersion` = `false` | CLI version to install. `1.3` or `1` installs the newest stable release that fits. |
| `url` | — | string | — | An `https` URL of a release archive (`.tar.gz`, or `.zip`) | When `command` = `install` and `isCustomVersion` = `true` | Where to download a custom CLI build. |
| `checksum` | — | string | — | A SHA-256 hex digest | When `command` = `install` and `isCustomVersion` = `true` | Expected SHA-256 of the archive at `url`. |
| `artifactRefs` | — | string | — | Comma-separated references, each `<registry>/<repository>@<digest>` | When `command` = `verify` or `sign` | Images to sign or verify. The agent does not track image pushes, so there is no default ([TD-201](../tech-debt.md#register)). |
| `trustPolicy` | — | filePath | — | — | When `command` = `verify` | Trust policy JSON file, relative to the repository. |
| `trustStore` | — | filePath | — | — | When `command` = `verify` | Trust store folder, relative to the repository, laid out as `x509/<type>/<name>/<certificate files>`, with `<type>` `ca`, `signingAuthority` or `tsa`. |
| `signatureFormat` | — | pickList | `cose` | `cose`, `jws` | No. Shown when `command` = `sign` | Envelope format of the signature. Unused while `sign` is a compile error. |
| `allowReferrersAPI` | — | boolean | `false` | `true`, `false` | No. Shown when `command` = `sign` or `verify` | Experimental. Find signatures through the registry's Referrers API. When the registry answers 404, fall back to the referrers tag schema. |
| `plugin` | — | pickList | `cloudKeyVault` | `cloudKeyVault` | When `command` = `sign` | Signing plugin. `cloudKeyVault`: the key lives in the key vault of the `cloud` connection's provider. A compile error. |
| `kvPluginVersion` | — | string | `1.2.1` | A released plugin version | When `plugin` = `cloudKeyVault` and `command` = `sign` | Version of the key vault plugin to download. |
| `kvServiceConection` | — | connection:cloud | — | A `cloud` connection | No. Shown when `plugin` = `cloudKeyVault` and `command` = `sign` | Connection that gives access to the key vault. A compile error. |
| `keyid` | — | string | — | — | When `plugin` = `cloudKeyVault` and `command` = `sign` | Identifier of the signing key or certificate in the vault. |
| `caCertBundle` | — | filePath | — | — | No. Shown when `plugin` = `cloudKeyVault` and `command` = `sign` | Certificate chain file: the root first, then each intermediate in chain order. |
| `selfSigned` | — | boolean | `false` | `true`, `false` | No. Shown when `plugin` = `cloudKeyVault` and `command` = `sign` | The signing certificate is self-signed. |
| `timestampURL` | — | string | — | An RFC 3161 timestamp authority URL | No. Shown when `command` = `sign` | Timestamp each signature with this authority. Needs CLI 1.2.0 or later. |
| `timestampRootCert` | — | filePath | — | — | No. Shown when `command` = `sign` | Root certificate of the timestamp authority. Needs CLI 1.2.0 or later. |

## Outputs

None.

## Behaviour

1. On a macOS agent, `install` and `verify` fail with a message that the task runs on Linux and
   Windows only: notation ignores `XDG_CONFIG_HOME` on macOS, so the task could not give it a
   configuration of the step's own.
2. `install`:
   - Takes the agent's OS and architecture: `linux` or `windows`, `amd64` or `arm64`.
   - With `isCustomVersion: false`, a full release number such as `1.3.2` is used as given. A
     shorter one, such as `1.3` or `1`, is resolved to the newest release that fits in the tool
     cache, and when none there fits, to the newest stable release that fits from the release
     list of the notation repository on GitHub
     (`api.github.com/repos/notaryproject/notation/releases`, the newest 100 releases).
   - Reuses a complete copy from the tool cache,
     `$(Agent.ToolsDirectory)/notation/<version>/<arch>`, when there is one.
   - Otherwise downloads
     `https://github.com/notaryproject/notation/releases/download/v<version>/notation_<version>_<os>_<arch>.tar.gz`
     (`.zip` on Windows) and checks it against the release's checksums file,
     `notation_<version>_checksums.txt`. A checksum that does not match fails the task; a
     missing checksums file is a warning. The server's externals mirror is not used yet
     ([TD-101](../tech-debt.md#register)).
   - With `isCustomVersion: true`, downloads `url`, which must be `https`, and checks it against
     `checksum`; a mismatch fails the task. The build is cached under `custom-<checksum>`, so a
     different build never reuses it. The archive holds `notation` at its root or in one top
     folder.
   - Puts the CLI on `PATH` for the rest of the job.
3. `sign`: a compile error ([TD-200](../tech-debt.md#register)). The agent refuses it too. The
   reference downloads the key vault plugin `kvPluginVersion`, gets vault access through
   `kvServiceConection`, and signs each reference with `keyid` in `signatureFormat`; none of
   that runs here.
4. `verify`:
   - Fails when `artifactRefs` is empty, with "artifactRefs is required: the agent does not
     track image pushes". The reference falls back to the image of the last push in the job.
   - Builds a notation configuration of the step's own in a new folder of
     `$(Agent.TempDirectory)`: `trustPolicy` is copied to `trustpolicy.json`, which notation 1.3.2
     reads (it does not read `trustpolicy.oci.json` alone), and to `trustpolicy.oci.json`; the
     `trustStore` folder is copied to `truststore`. A trust store without an `x509` folder fails
     the task. The agent user's own notation configuration is not read or changed. notation
     finds the folder through `XDG_CONFIG_HOME` on Linux and `APPDATA` on Windows, which the
     task sets for each `notation` run only. The folder is removed when the step ends.
   - Runs `notation verify <reference>` for each reference, in `$(Build.SourcesDirectory)`.
     `allowReferrersAPI: true` adds `--allow-referrers-api` and sets `NOTATION_EXPERIMENTAL=1`,
     which notation before 1.2 needs; notation 1.2 and later always try the Referrers API first
     and warn that the flag is deprecated.
5. `verify` needs the CLI on `PATH`, so run `install` earlier in the job. Registry credentials
   come from a docker config: notation reads the one that `DOCKER_CONFIG` names, or
   `~/.docker/config.json` of the agent's user. `ContainerImage@1` with `command: login` sets
   `DOCKER_CONFIG` to the job's own docker config for the later steps, so its login reaches
   `verify`. A public registry needs no login.
6. The task fails when any reference fails to verify. Every reference is tried, so the log
   shows each one that fails.

## Examples

Install the CLI and verify an image before deployment:

```yaml
steps:
  - task: ContainerImage@1
    inputs:
      command: login
      containerRegistry: internal-registry
  - task: ImageSign@1
    inputs:
      command: install
      version: '1.3'
  - task: ImageSign@1
    inputs:
      command: verify
      artifactRefs: registry.internal/acme/orders-api@sha256:7d3e0c5a9b1f2e4d6c8a0b2d4f6e8a0c2e4f6a8b0d2f4e6a8c0b2d4f6e8a0c2e
      trustPolicy: ./signing/trust-policy.json
      trustStore: ./signing/truststore/
```

Install a custom build:

```yaml
steps:
  - task: ImageSign@1
    inputs:
      command: install
      isCustomVersion: true
      url: https://downloads.example.internal/notation/notation_1.3.2_linux_amd64.tar.gz
      checksum: 4f6e8a0c2e4f6a8b0d2f4e6a8c0b2d4f6e8a0c2e7d3e0c5a9b1f2e4d6c8a0b2d
```

## Migrating

See [task-map](../migration/task-map.md).
