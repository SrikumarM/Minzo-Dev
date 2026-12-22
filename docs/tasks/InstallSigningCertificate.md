# InstallSigningCertificate@1

> Status: implemented after v1, in batch macOS (ADR 0028). Not yet run on a real Mac: its tests run it against fake `security` and `openssl` programs (TD-212).
>
> Tier: T3. Implemented after the v1 core.

## Purpose

Imports an Apple code-signing certificate into a keychain on a macOS build agent, so that later
Xcode steps can sign iOS/macOS apps. The certificate comes from the secure-files library as a
`.p12` file. The task reports the signing identity and the keychain path as outputs.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS agents only ([agents.md](../agents.md#macos-install)). On another agent the step fails. |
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

1. The agent fetches `certSecureFile` into `$(Agent.TempDirectory)` under a name of its own, as
   [`SecureFileDownload@1`](SecureFileDownload.md) fetches a file, and deletes it when the step
   ends.
2. It reads the certificate with `openssl pkcs12 -nokeys -clcerts -passin env:CERT_PWD` and
   `opensslPkcsArgs`, so `certPwd` reaches `openssl` in its environment, not on its command line.
   From the printed certificate it takes the subject's Common Name, used when `signingIdentity`
   is empty, and the SHA-1 fingerprint. It runs macOS's own `/usr/bin/openssl` (LibreSSL) when
   that file exists, else the `openssl` on `PATH`: LibreSSL reads the RC2 and 3DES ciphers of the
   `.p12` files Keychain Access exports, which OpenSSL 3 reads only with `-legacy`. When
   `openssl` fails with `unsupported` in its error, the task runs it once more with `-legacy`
   added, unless `opensslPkcsArgs` already holds it.
3. It prepares the keychain:
   - `temp`: creates `signing-<random>.keychain-db` in `$(Agent.TempDirectory)`, with
     `keychainPassword` or a generated 26-character password, which joins the log's masked
     values.
   - `default`: unlocks the keychain that `security default-keychain` names with
     `keychainPassword`.
   - `custom`: creates the keychain at `customKeychainPath`, and its folder, when it is missing,
     then unlocks it with `keychainPassword`. macOS stores a keychain named `x.keychain` as the
     file `x.keychain-db`, so for a path that ends in `.keychain` the task looks for both files,
     uses the one that exists, and creates `x.keychain-db` when neither does. The
     `keychainPath` output is that file.

   A keychain the task creates is set to lock after 6 hours idle (`set-keychain-settings -lut
   21600`). A `temp` or `custom` keychain goes to the front of the user's keychain search list,
   where `codesign` looks for identities. A keychain the list already holds, by either name, is
   not added again.
4. It imports the certificate and its private key with `security import -A -t cert -f pkcs12`.
   `-A` lets any program on the agent use the key without a prompt, as the reference does. With
   `setUpPartitionIdACLForPrivateKey: true`, it also runs `security set-key-partition-list -S
   apple-tool:,apple:,codesign: -s`. When `security import` answers that the item already exists in
   the keychain, the step logs that and goes on: the identity is there.
5. It sets the outputs.
6. When the job ends, the agent cleans up:
   - `temp`: deletes the keychain.
   - `deleteCert: true`: removes the certificate and its private key from the keychain
     (`security delete-identity` by the SHA-1 fingerprint), but only when this step imported
     them: an identity that was already in the keychain stays.
   - `deleteCustomKeychain: true`: deletes the custom keychain file.
   - `temp` and `custom`: sets the user's keychain search list back to what it was before the
     step.
7. The task fails when the secure file is missing or not authorised for the pipeline (its pipeline
   permissions, branch control or approval, [environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)), a password
   is wrong, or the keychain cannot be created or unlocked.

`security` takes passwords only as arguments: `create-keychain -p`, `unlock-keychain -p`,
`import -P` and `set-key-partition-list -k`. The log masks them, but another user of the Mac can
read them in the process list while the command runs (TD-209).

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
