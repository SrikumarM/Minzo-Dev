# SecureFileDownload@1

> Status: implemented in milestone M11. `secureFile` must be literal in the stored job message; `retryCount` and `socketTimeout` are ignored (TD-67).

> Tier: T1. Implemented in v1.

## Purpose

Downloads a file from the secure-files library into the agent's temp folder and gives its path
to later steps. The agent deletes the file when the job ends.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

Admins upload secure files to a project's library (`/api/secure-files`, at most 1 MiB,
TD-65). The server refuses a new name made of digits only (422),
because a value of digits can name a file by id. A file that already has such a name keeps working. Any pipeline of that project may use them
(TD-64); a run from a fork may not.

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `secureFile` | — | secureFile | — | A file in the project's library | Yes | The file to fetch, by the name it was given at upload (any letter case) or by its id. A name match comes first; a value of digits matches an id only when no file has that name. The name at upload can differ from the original file name. Template parameters and `${{ }}` work; a runtime `$(variable)` does not (TD-67). |
| `retryCount` | — | string | `8` | `0` or more | No | Accepted and ignored: the agent's own retry covers a lost connection (TD-67). |
| `socketTimeout` | — | string | — | Milliseconds | No | Accepted and ignored (TD-67). |

## Outputs

| Output | Description |
|---|---|
| `secureFilePath` | Full path of the downloaded file. Read it as `$(<stepName>.secureFilePath)`. |

## Behaviour

1. The agent requests the file from the server for this job. The server gives it only when a
   `SecureFileDownload` step of the job has that `secureFile` value (any letter case), the file
   belongs to the run's project, and the run is not from a fork. The server looks the value up
   by name first, in any letter case. A value of digits matches a file by id only when no file
   of the project has that name. The file's pipeline permissions, branch control and approval
   checks apply too ([environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)):
   a file with an approval check is given only to a stage that waited for its approval, so name
   it without a `$(variable)`.
2. The agent saves it in `$(Agent.TempDirectory)` under its name at upload, readable only by
   the agent's user.
3. The task sets `secureFilePath`. It sets no other variable.
4. When the job ends, whatever its result (succeeded, failed or canceled), the agent deletes
   the file.

One step fetches one file. The task fails when the file does not exist, the job may not use
it (both answer `secure file '<name>' is not available to this job`), or the download fails.
The file's content is not masked in logs (TD-03).

## Examples

Sign a package with a certificate from the library:

```yaml
steps:
  - task: SecureFileDownload@1
    name: cert
    displayName: Fetch signing certificate
    inputs:
      secureFile: codesign.pfx
  - powershell: |
      $certPassword = ConvertTo-SecureString $env:CERT_PASSWORD -AsPlainText -Force
      Import-PfxCertificate -FilePath '$(cert.secureFilePath)' -CertStoreLocation Cert:\CurrentUser\My -Password $certPassword
    env:
      CERT_PASSWORD: $(CodesignPassword)   # secrets need explicit mapping
```

Use a kubeconfig file on a Linux agent:

```yaml
steps:
  - task: SecureFileDownload@1
    name: kube
    inputs:
      secureFile: staging-kubeconfig
      retryCount: '3'
  - bash: kubectl --kubeconfig "$(kube.secureFilePath)" get pods -n orders
```

## Migrating

See [task-map](../migration/task-map.md).
