# FileDecrypt@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

## Purpose

Decrypts a file that was encrypted with `openssl enc` and a passphrase, so a repository can
keep a secret file, such as a signing key or a config, in encrypted form.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. Whether the task calls an `openssl` binary or decrypts with its own code: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cipher` | — | string | `des3` | An `openssl enc` cipher name, such as `aes-256-cbc` | Yes | Cipher the file was encrypted with. |
| `inFile` | — | filePath | — | — | Yes | Encrypted file, relative to `workingDirectory` or absolute. |
| `passphrase` | — | string | — | — | Yes | Passphrase the file was encrypted with. Pass it from a secret variable. |
| `outFile` | — | filePath | — | — | No | Where to write the decrypted file. Empty means `inFile` with `.out` appended. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder that relative paths start from. Empty means the root of the repository. |

## Outputs

None.

## Behaviour

1. Resolve `inFile` and `outFile` against `workingDirectory`.
2. Decrypt `inFile` with `cipher` and `passphrase`, the way `openssl enc -d` does. The key
   derivation options, such as the digest and `-pbkdf2`: TBD.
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
