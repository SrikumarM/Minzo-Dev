# SshKeySetup@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: T3. Backlog, no date set.

## Purpose

Makes an SSH private key from the secure-files library available to the rest of the job, for
git over SSH and other ssh tooling on the agent. It trusts the given host key, loads the private
key into an `ssh-agent`, and can add a host entry to the SSH config file. Everything it adds is
removed when the job ends.

This task works only on the agent itself. It does not log in to other machines, so it is not in
the Gated tier.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows. The OpenSSH client (`ssh-agent`, `ssh-add`) must be on the agent. Whether this becomes an automatic demand: TBD. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `knownHostsEntry` | `hostName` | string | — | One `known_hosts` line, as `ssh-keyscan` prints it | Yes | Host key that the job trusts, written to `known_hosts`. |
| `sshPublicKey` | — | string | — | An OpenSSH public key line | No | Public half of the key. |
| `sshPassphrase` | — | string | — | — | No | Passphrase of the private key, when it has one. Keep it in a secret variable. |
| `sshKeySecureFile` | — | secureFile | — | A private key file in the secure-files library | Yes | Private key to load. |
| `addEntryToConfig` | — | boolean | `false` | `true`, `false` | No | Also write a `Host` entry for this key to the SSH config file, so later steps can use the alias. |
| `configHostAlias` | — | string | — | — | When `addEntryToConfig` = `true` | Name of the `Host` entry. |
| `configHostname` | — | string | — | — | When `addEntryToConfig` = `true` | `HostName` value of the entry. |
| `configUser` | — | string | — | — | No. Shown when `addEntryToConfig` = `true` | `User` value of the entry. |
| `configPort` | — | string | — | A port number | No. Shown when `addEntryToConfig` = `true` | `Port` value of the entry. |

## Outputs

None. The task sets `SSH_AUTH_SOCK` and `SSH_AGENT_PID` for the later steps of the job. Whether
they are exposed as job variables or only as environment variables: TBD.

## Behaviour

1. The agent fetches `sshKeySecureFile` into `$(Agent.TempDirectory)`, as
   [`SecureFileDownload@1`](SecureFileDownload.md) does, and limits the file's permissions to
   the agent user.
2. It appends `knownHostsEntry` to the agent user's `known_hosts` file.
3. It starts an `ssh-agent` for the job and adds the key with `ssh-add`, using `sshPassphrase`
   when set. What the task does with `sshPublicKey` (written next to the key, or checked against
   it): TBD.
4. With `addEntryToConfig: true`, it writes a `Host <configHostAlias>` entry with `HostName`,
   `User`, `Port` and `IdentityFile` to the agent user's SSH config file. The key file then stays
   on disk until the job ends.
5. It makes `SSH_AUTH_SOCK` and `SSH_AGENT_PID` available to the later steps of the job.
6. When the job ends, the agent stops the `ssh-agent`, deletes the key file, and removes the
   `known_hosts` line and the config entry it added.
7. The task fails when the secure file is missing or not authorised, or when `ssh-add` rejects
   the key or the passphrase.

## Examples

Clone a second repository over SSH:

```yaml
steps:
  - task: SshKeySetup@1
    inputs:
      knownHostsEntry: git.example.internal ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleHostKeyOnly
      sshKeySecureFile: deploy-key
  - script: git clone git@git.example.internal:platform/shared-config.git
```

Add a config alias for a host on a custom port:

```yaml
steps:
  - task: SshKeySetup@1
    inputs:
      hostName: '[git.example.internal]:2222 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleHostKeyOnly'
      sshKeySecureFile: mirror-key
      sshPassphrase: $(mirrorKeyPassphrase)
      addEntryToConfig: true
      configHostAlias: mirror
      configHostname: git.example.internal
      configUser: git
      configPort: '2222'
  - script: git push mirror:platform/orders-api.git HEAD:main
```

## Migrating

See [task-map](../migration/task-map.md).
