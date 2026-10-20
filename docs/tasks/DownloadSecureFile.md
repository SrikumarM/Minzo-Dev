# DownloadSecureFile@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Downloads a file from the secure-files library into the agent's temp folder and gives its path
to later steps. The agent deletes the file when the job ends.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

Admins upload secure files in the platform's library. Rules for which pipelines may use a given
secure file: TBD.

## Inputs

`—` in the Default column means no default.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `secureFile` | secureFile | — | A file in the secure-files library | Yes | The file to download. Whether it is chosen by name, id or both: TBD. |
| `retryCount` | int | `8` | `0` or more | No | Extra download attempts after a failure. Wait between attempts: TBD. |

## Outputs

| Output | Description |
|---|---|
| `secureFilePath` | Full path of the downloaded file. Read it as `$(<stepName>.secureFilePath)`. |

## Behaviour

1. The agent requests the file from the server for this job.
2. The agent saves it in `$(Agent.TempDirectory)`. A failed download is tried again up to
   `retryCount` times.
3. The task sets `secureFilePath`.
4. When the job ends, whatever its result, the agent deletes the file.

The task fails when the file does not exist, the job may not use it, or every attempt fails.

## Examples

Sign a package with a certificate from the library:

```yaml
steps:
  - task: DownloadSecureFile@1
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
  - task: DownloadSecureFile@1
    name: kube
    inputs:
      secureFile: staging-kubeconfig
      retryCount: 3
  - bash: kubectl --kubeconfig "$(kube.secureFilePath)" get pods -n orders
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
