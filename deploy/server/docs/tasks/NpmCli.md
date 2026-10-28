# NpmCli@1

> Status: implemented after v1, in the fourth Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own: a *feed* on
> this page is a `package-feed` connection.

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
| `customCommand` | — | string | — | — | Yes, when `command` = `custom` | Command and arguments after `npm`, for example `dist-tag ls my-package`. Words split at white space; wrap an argument with spaces in `'` or `"`. There are no escapes. |
| `customRegistry` | — | pickList | `useNpmrc` | `useNpmrc` (registries in my `.npmrc`), `useFeed` (one feed chosen here) | No. Shown when `command` = `install`, `ci` or `custom`. | Where the registries for the command come from. |
| `customFeed` | — | connection:package-feed | — | One `package-feed` connection | Yes, when `command` = `install`, `ci` or `custom`, and `customRegistry` = `useFeed` | Feed the command uses as its only registry. |
| `customEndpoint` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No. Shown when `command` = `install`, `ci` or `custom`, and `customRegistry` = `useNpmrc`. | Connections for the registries named in the project `.npmrc`. Each brings its own URL and credentials. |
| `publishRegistry` | — | pickList | `useExternalRegistry` | `useExternalRegistry` (a registry reached through a connection), `useFeed` (one feed chosen here) | No. Shown when `command` = `publish`. | Which registry `npm publish` targets. |
| `publishFeed` | — | connection:package-feed | — | One `package-feed` connection | Yes, when `publishRegistry` = `useFeed` and `command` = `publish` | Feed to publish to. |
| `publishPackageMetadata` | — | boolean | `true` | `true`, `false` | No. Shown when `command` = `publish` and `publishRegistry` = `useFeed`. | Accepted so that migrated pipelines compile, and has no effect: the platform keeps no package metadata, since it hosts no feed. |
| `publishEndpoint` | — | connection:package-feed | — | One `package-feed` connection | Yes, when `publishRegistry` = `useExternalRegistry` and `command` = `publish` | Connection to the registry to publish to. |

## Outputs

None.

## Behaviour

1. Change to `workingDir`, or to `System.DefaultWorkingDirectory` when it is empty.
2. Find `npm` on the step's `PATH`, which includes what `InstallNode@1` put there. Without it,
   the task fails.
3. Pick the feeds whose credentials the command gets:
   - `command: publish`: `publishFeed` or `publishEndpoint`, by `publishRegistry`.
   - `customRegistry: useFeed`: `customFeed`.
   - Otherwise: each connection in `customEndpoint`.
4. Write a temporary user config to `Agent.TempDirectory`: the agent user's own config
   (`NPM_CONFIG_USERCONFIG`, else `~/.npmrc`), then one auth entry per feed, keyed by the
   feed URL in npm's `//host/path/` form. A token feed gets `:_authToken=`; a user name and
   password feed gets `:username=` and `:_password=` (base64). npm sends an entry only to a
   registry whose URL starts with that key, so the registries in the project `.npmrc` must
   match the connection URLs.
5. Run npm with `NPM_CONFIG_USERCONFIG` pointing at that file. The project `.npmrc` is read as
   usual and is never changed. With one feed chosen here (`publish`, or `useFeed`), npm also
   gets `NPM_CONFIG_REGISTRY` set to that feed's URL, which outranks the project `.npmrc`. A
   scoped `@scope:registry` in the project `.npmrc` still wins for that scope.

   | `command` | What runs |
   |---|---|
   | `ci` | `npm ci` |
   | `install` | `npm install` |
   | `publish` | `npm publish` |
   | `custom` | `npm <customCommand>` |

6. With `verbose: true`, add `--verbose`. `custom` ignores `verbose`.
7. A non-zero exit code from npm fails the task.
8. The task deletes the temporary user config when npm ends. If the agent stops first, the
   file goes when the agent empties `Agent.TempDirectory` at the end of the job. The secret
   masker hides the tokens and passwords in the log, in their base64 form too.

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
