# CloudCommand@1

> Status: implemented (design/cloud-tasks-plan.md). Needs a cloud connection (AWS, Azure or OCI).

> Tier: Cloud.

## Purpose

Signs in to a cloud connection and runs that provider's CLI (`aws`, `az` or `oci`) with an
argument list. The command runs directly, with **no shell**, so a pipeline value cannot inject a
second command. For pipes, loops or several commands, use `CloudCli@1`.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | The provider's CLI on the agent's `PATH`: `aws`, `az` or `oci`. Install it on the image or with an install step. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | — | connection:cloud | — | — | Yes | A cloud connection of the project. Its provider decides which CLI runs: `aws`, `az` or `oci`. |
| `region` | — | string | — | — | No | Region for the command. Overrides the connection's default region. On Azure, region is per-command, not an environment default. |
| `command` | — | string | — | — | Yes | The command path, without the CLI name, for example `s3 sync` or `os object bulk-upload`. Split into words at spaces; each word is a subcommand name. Flags and values go in `arguments`. |
| `arguments` | — | string | — | — | No | The command's arguments, such as `./dist s3://bucket --delete`. Split into words at spaces; quote a word with `'` or `"` to keep its spaces. Never passed through a shell. |
| `workingDirectory` | — | filePath | — | — | No | Folder the command runs in, relative to `$(System.DefaultWorkingDirectory)`. When it is empty, the repository root is used. |
| `failOnStandardError` | — | boolean | `false` | `true`, `false` | No | Fail the step when the command writes anything to standard error. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. It reads `cloudConnection` and picks the CLI from the connection's provider: `aws`, `az` or
   `oci`. When that CLI is not on the step's `PATH`, the task fails, naming it.
3. It builds the CLI's environment from the connection's credentials and the region (`region`, or
   the connection's default). Secrets are set as environment variables, never on the command line,
   and are masked in the log. On OCI the private key is written to a `0600` file and passed by
   path; the file is deleted when the step ends. An `ambient` connection sets no secret and the
   CLI takes the agent's own instance identity.
4. It runs `<cli> <command> <arguments>` in `workingDirectory`, with no shell: `command` and
   `arguments` are split into words, and each word is one argument.
5. A non-zero exit code fails the task; so does any standard-error output when
   `failOnStandardError` is `true`.

## Examples

Sync a folder to S3 on AWS, deploy a web app on Azure, and upload to object storage on OCI — the
same task, one connection each:

```yaml
steps:
  - task: CloudCommand@1
    displayName: Sync the bundle
    inputs:
      cloudConnection: prod-aws
      region: ap-southeast-1
      command: s3 sync
      arguments: ./dist s3://ibe-web-prod --delete
      failOnStandardError: true
  - task: CloudCommand@1
    displayName: Deploy the web app
    inputs:
      cloudConnection: prod-azure
      command: webapp deploy
      arguments: --resource-group rg-prod --name ibe-web --src-path ./dist/app.zip
  - task: CloudCommand@1
    displayName: Upload to object storage
    inputs:
      cloudConnection: prod-oci
      command: os object bulk-upload
      arguments: --bucket-name ibe-web-prod --src-dir ./dist
```

## Migrating

See [task-map](../migration/task-map.md).
