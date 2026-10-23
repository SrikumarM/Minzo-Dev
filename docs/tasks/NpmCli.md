# NpmCli@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Runs `npm ci`, `npm install`, `npm publish` or any other npm command, with credentials for
private registries taken from `package-feed` connections.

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
| `command` | — | pickList | `install` | `ci`, `install`, `publish`, `custom` | Yes | npm command to run. `install` installs locally; use `custom` with `install -g` for a global install. |
| `workingDir` | — | filePath | — | — | No | Folder that holds `package.json` and `.npmrc`. Give the folder, not a file. |
| `verbose` | — | boolean | — | `true`, `false` | No. Shown when `command` = `install`, `ci` or `publish`. | Turn on verbose npm logging. |
| `customCommand` | — | string | — | — | Yes, when `command` = `custom` | Command and arguments after `npm`, for example `dist-tag ls my-package`. Escape a `"` inside an argument as `\"` and wrap that argument in `"`. |
| `customRegistry` | — | pickList | `useNpmrc` | `useNpmrc` (registries in my `.npmrc`), `useFeed` (one feed chosen here) | No. Shown when `command` = `install`, `ci` or `custom`. | Where the registries for the command come from. |
| `customFeed` | — | string | — | One feed name | Yes, when `command` = `install`, `ci` or `custom`, and `customRegistry` = `useFeed` | Feed to write into the generated `.npmrc`. The name must match a `package-feed` connection. |
| `customEndpoint` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No. Shown when `command` = `install`, `ci` or `custom`, and `customRegistry` = `useNpmrc`. | Connections for the registries named in the project `.npmrc`. Each brings its own URL and token. |
| `publishRegistry` | — | pickList | `useExternalRegistry` | `useExternalRegistry` (a registry reached through a connection), `useFeed` (one feed chosen here) | No. Shown when `command` = `publish`. | Which registry `npm publish` targets. |
| `publishFeed` | — | string | — | One feed name | Yes, when `publishRegistry` = `useFeed` and `command` = `publish` | Feed to publish to. The name must match a `package-feed` connection. |
| `publishPackageMetadata` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `publish` and `publishRegistry` = `useFeed`. | Attach run data (run number, repository, commit) to the published package. Where the platform keeps that data: TBD. |
| `publishEndpoint` | — | connection:package-feed | — | One `package-feed` connection | Yes, when `publishRegistry` = `useExternalRegistry` and `command` = `publish` | Connection to the registry to publish to. |

## Outputs

None.

## Behaviour

1. Change to `workingDir`, or to the default working directory when it is empty.
2. Prepare credentials for the command:
   - `customRegistry: useNpmrc`: for each registry in the project `.npmrc` whose URL matches a
     connection in `customEndpoint`, add an auth entry with that token.
   - `customRegistry: useFeed`: write a temporary `.npmrc` that names only `customFeed`, with
     its token.
   - `command: publish`: point the publish at `publishFeed` or `publishEndpoint`, with that
     token.
3. Credentials go into a temporary `.npmrc` that the task passes with `--userconfig`. The
   project `.npmrc` is not changed.
4. Run the command:

   | `command` | What runs |
   |---|---|
   | `ci` | `npm ci` |
   | `install` | `npm install` |
   | `publish` | `npm publish` |
   | `custom` | `npm <customCommand>` |

5. With `verbose: true`, add `--verbose`.
6. A non-zero exit code from npm fails the task.
7. The task deletes the temporary `.npmrc` at the end of the step. The secret masker hides
   the tokens in the log.

## Examples

Install from the registries in the project `.npmrc`:

```yaml
steps:
  - task: NpmCli@1
    inputs:
      command: ci
      workingDir: web
      customEndpoint: npm-internal
```

Publish to a registry through a connection:

```yaml
steps:
  - task: NpmCli@1
    inputs:
      command: publish
      workingDir: packages/ui-kit
      publishRegistry: useExternalRegistry
      publishEndpoint: npm-internal
```

## Migrating

See [task-map](../migration/task-map.md).
