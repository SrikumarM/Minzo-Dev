# FileDecrypt@1

> Status: implemented after v1, in the first Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

## Purpose

Decrypts a file that was encrypted with `openssl enc` and a passphrase, so a repository can
keep a secret file, such as a signing key or a config, in encrypted form.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The agent decrypts with its own code; no `openssl` binary is needed. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cipher` | — | string | `des3` | `des3`, `des-ede3-cbc`, `aes-128-cbc`, `aes-192-cbc`, `aes-256-cbc` | Yes | Cipher the file was encrypted with. |
| `inFile` | — | filePath | — | — | Yes | Encrypted file, relative to `workingDirectory` or absolute. |
| `passphrase` | — | string | — | — | Yes | Passphrase the file was encrypted with. Pass it from a secret variable. |
| `outFile` | — | filePath | — | — | No | Where to write the decrypted file. Empty means `inFile` with `.out` appended. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder that relative paths start from. Empty means the root of the repository. |

## Outputs

None.

## Behaviour

1. Resolve `inFile` and `outFile` against `workingDirectory`.
2. Decrypt `inFile` with `cipher` and `passphrase`, the way `openssl enc -d` of OpenSSL 1.1 and
   later does with its defaults: the key and IV come from `EVP_BytesToKey` with SHA-256 over the
   passphrase and the salt after the `Salted__` header (no salt when the file has none). A file
   written with `-pbkdf2` or `-md md5` does not decrypt ([TD-148](../tech-debt.md#register)).
3. Write the result to `outFile`. The passphrase never appears in the log.
4. The task fails when the cipher is unknown, the passphrase is wrong, or a file cannot be read
   or written.

## Examples

```yaml
variables:
  - group: signing-secrets          # holds the secret variable signingPassphrase
steps:
  - task: FileDecrypt@1
    inputs:
      cipher: aes-256-cbc
      inFile: deploy/signing-key.pem.enc
      passphrase: $(signingPassphrase)
      outFile: $(Agent.TempDirectory)/signing-key.pem
```

## Migrating

See [task-map](../migration/task-map.md).
