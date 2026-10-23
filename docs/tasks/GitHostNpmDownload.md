# GitHostNpmDownload@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `NpmCli@1` with a `package-feed` connection to the git host's npm
> registry instead.

## Purpose

Downloads one version of an npm package from the npm registry of a git host, through a
`package-feed` connection, into a folder on the agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | `npm` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `packageName` | — | string | — | — | Yes | Package to download, for example `@acme/ui-kit`. |
| `version` | — | string | — | — | Yes | Exact package version to download. |
| `externalRegistryCredentials` | `externalEndpoints` | connection:package-feed | — | One `package-feed` connection | Yes | Connection to the git host's npm registry. It gives the registry URL and token. |
| `installDirectory` | `packagesDirectory` | filePath | — | — | No | Folder to put the package in. Empty means the default working directory. |

## Outputs

None.

## Behaviour

1. Write a temporary `.npmrc` that points at the registry of `externalRegistryCredentials`,
   with its token.
2. Run `npm install <packageName>@<version>` with `installDirectory` as the prefix.
3. Delete the temporary `.npmrc`.
4. A non-zero exit code from npm fails the task.

## Examples

```yaml
steps:
  - task: GitHostNpmDownload@1
    inputs:
      packageName: '@acme/ui-kit'
      version: 4.2.0
      externalRegistryCredentials: githost-npm
      installDirectory: $(Agent.TempDirectory)/ui-kit
```

## Migrating

See [task-map](../migration/task-map.md).
