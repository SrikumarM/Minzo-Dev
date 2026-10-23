# InstallSigningCertificate@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: T3. Backlog, no date set.

## Purpose

Imports an Apple code-signing certificate into a keychain on a macOS build agent, so that later
Xcode steps can sign iOS/macOS apps. The certificate comes from the secure-files library as a
`.p12` file. The task reports the signing identity and the keychain path as outputs.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS agents. Agent support for macOS: TBD. |
| Automatic demands | `xcode` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `certSecureFile` | — | secureFile | — | A `.p12` file in the secure-files library | Yes | Certificate and private key to import. |
| `certPwd` | — | string | — | — | No | Password of the `.p12` file. Keep it in a secret variable. |
| `keychain` | — | pickList | `temp` | `default`, `temp`, `custom` | Yes | Keychain that receives the certificate. `default`: the agent user's default keychain. `temp`: a keychain made for this job and removed when the job ends. `custom`: the keychain at `customKeychainPath`. |
| `keychainPassword` | — | string | — | — | When `keychain` = `custom` or `default` | Password that unlocks the keychain. For `temp`, the task generates one when this is empty. Keep it in a secret variable. |
| `customKeychainPath` | — | filePath | — | — | When `keychain` = `custom` | Full path of the keychain file. The task creates the file when it is missing. |
| `deleteCert` | — | boolean | — | `true`, `false` | No. Shown when `keychain` = `custom` or `default` | Remove the imported certificate from the keychain when the job ends. |
| `deleteCustomKeychain` | — | boolean | — | `true`, `false` | No. Shown when `keychain` = `custom` | Delete the custom keychain file from the agent when the job ends. |
| `signingIdentity` | — | string | — | — | No | Common Name of the certificate's subject. When it is empty, the task reads the name from the certificate. |
| `setUpPartitionIdACLForPrivateKey` | — | boolean | — | `true`, `false` | No | Add a `partition_id` access entry to the imported private key, so `codesign` can use the key without a prompt. |
| `opensslPkcsArgs` | — | string | — | — | No | Extra arguments for the `openssl pkcs12` call that reads the certificate's details. |

## Outputs

| Output | Description |
|---|---|
| `signingIdentity` | Common Name used for signing: the input value, or the name read from the certificate. |
| `keychainPath` | Path of the keychain that now holds the certificate. |

Read them as `$(<stepName>.signingIdentity)` and `$(<stepName>.keychainPath)`.

## Behaviour

1. The agent fetches `certSecureFile` into `$(Agent.TempDirectory)`, as
   [`SecureFileDownload@1`](SecureFileDownload.md) does.
2. It reads the certificate with `openssl pkcs12`, using `certPwd` and `opensslPkcsArgs`. When
   `signingIdentity` is empty, it takes the subject's Common Name.
3. It prepares the keychain:
   - `temp`: creates a new keychain under `$(Agent.TempDirectory)`, with `keychainPassword` or a
     generated password, and adds it to the search list.
   - `default`: unlocks the default keychain with `keychainPassword`.
   - `custom`: creates the keychain at `customKeychainPath` when it is missing, then unlocks it.
4. It imports the certificate and its private key. With `setUpPartitionIdACLForPrivateKey:
   true`, it also sets the key's partition list for `codesign`.
5. It sets the outputs.
6. When the job ends, the agent cleans up:
   - `temp`: deletes the keychain.
   - `deleteCert: true`: removes the certificate from the keychain.
   - `deleteCustomKeychain: true`: deletes the custom keychain file.
   - It always deletes the downloaded `.p12` file.
7. The task fails when the secure file is missing or not authorised for the pipeline, a password
   is wrong, or the keychain cannot be unlocked.

## Examples

Import a distribution certificate into a temporary keychain and sign with it:

```yaml
steps:
  - task: InstallSigningCertificate@1
    name: cert
    inputs:
      certSecureFile: ios-distribution.p12
      certPwd: $(p12Password)
  - script: >-
      xcodebuild -scheme App -archivePath $(Build.ArtifactStagingDirectory)/App.xcarchive archive
      CODE_SIGN_IDENTITY="$(cert.signingIdentity)"
      OTHER_CODE_SIGN_FLAGS="--keychain $(cert.keychainPath)"
```

Use a custom keychain that is removed after the job:

```yaml
steps:
  - task: InstallSigningCertificate@1
    inputs:
      certSecureFile: mac-developer-id.p12
      certPwd: $(p12Password)
      keychain: custom
      keychainPassword: $(keychainPassword)
      customKeychainPath: $(Agent.TempDirectory)/signing.keychain-db
      deleteCustomKeychain: true
      setUpPartitionIdACLForPrivateKey: true
```

## Migrating

See [task-map](../migration/task-map.md).
