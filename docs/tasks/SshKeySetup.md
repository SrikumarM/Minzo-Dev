# SshKeySetup@1

> Status: implemented after v1, in batch T3-1 (ADR 0028).

> Tier: T3. Implemented after the v1 core.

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
| Platforms | Linux and Windows. The OpenSSH client (`ssh-agent`, `ssh-add`) must be on the step's `PATH`; without it the task fails. On Windows that must be Git for Windows' OpenSSH (its `usr/bin` first on `PATH`): the system OpenSSH runs `ssh-agent` as a service and is not supported (TD-169). |
| Automatic demands | None. The agent reports no capability for the OpenSSH client. |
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

None. The task sets `SSH_AUTH_SOCK` and `SSH_AGENT_PID` for the later steps of the job as
environment variables only, not as variables, so `$(SSH_AUTH_SOCK)` does not expand. A step's
own `env:` still wins over them.

## Behaviour

1. The agent fetches `sshKeySecureFile` into a file of its own in `$(Agent.TempDirectory)`, so
   it neither replaces nor deletes the file a [`SecureFileDownload@1`](SecureFileDownload.md)
   step wrote for the same secure file, and limits the file's permissions to the agent user. The server gives the file to the job only because this step names it.
2. It appends `knownHostsEntry` to `~/.ssh/known_hosts` of the agent user. An entry with a line break
   in it fails the task, and so does a line break in a `config*` input. A line the file
   already holds is not added again, and is not removed at the end.
3. It starts an `ssh-agent -s` for the job, or uses the one an earlier `SshKeySetup@1` step of
   the same job started, so every key of the job stays loaded. An `ssh-agent` the agent process
   inherited is never used. It adds the key with `ssh-add -t <seconds>`, the time the job may
   still run, its cancel timeout included, or 24 hours for a job without a timeout
   (TD-174), so the key leaves the agent even when the job end cannot stop
   it. The passphrase
   reaches `ssh-add` through an askpass script in `Agent.TempDirectory` that answers once from
   the environment, so a wrong passphrase fails the task at once instead of being asked for
   again; the masker hides it in the log. Without `addEntryToConfig`, the key file is deleted
   once the agent holds the key.
4. With `addEntryToConfig: true`, it writes a `Host <configHostAlias>` entry with `HostName`,
   `User`, `Port` and `IdentityFile` to `~/.ssh/config` of the agent user. The key file then
   stays on disk until the job ends, and `sshPublicKey`, when set, is written next to it as
   `<key>.pub`, where `ssh` looks for the public half of an `IdentityFile`. Without the config
   entry, `sshPublicKey` is not used.
5. It makes `SSH_AUTH_SOCK` and `SSH_AGENT_PID` available to the later steps of the job.
6. When the job ends, whatever its result, the agent stops the `ssh-agent` (`ssh-agent -k`;
   on Windows it ends with the job's other processes first, which is no warning),
   deletes the key file with the rest of `Agent.TempDirectory`, and removes the `known_hosts`
   line and the config entry it added, leaving the rest of both files as it was. A cleanup that
   fails is a warning of the job. Two agents that run under one user on one machine share these
   files while their jobs run (TD-168).
7. The task fails when the secure file is missing or not authorised (its pipeline permissions,
   branch control or approval, [environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)), or when `ssh-add` rejects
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
