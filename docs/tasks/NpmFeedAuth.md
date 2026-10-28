# NpmFeedAuth@1

> Status: implemented after v1, in the fourth Tier 2 batch ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Gives the rest of the job credentials for the private npm registries an `.npmrc` file names. Tools
that call npm themselves, such as gulp, Grunt or a plain `script` step, then reach those
registries. `NpmCli@1` handles its own credentials and does not need it; a later `NpmCli@1` step
keeps the entries this task wrote.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run npm itself. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose token the task writes for the registry in `feedUrl`. Needs `feedUrl`. Cannot be combined with `customEndpoint`. |
| `feedUrl` | — | string | — | An npm registry URL | No | Registry that gets the `feedConnection` token, for example `https://feeds.example.internal/npm/shared/registry/`. Needs `feedConnection`. |
| `workingFile` | — | filePath | — | — | Yes | The `.npmrc` file whose registries need credentials, for example `packages/web/.npmrc`. Give the file itself, not its folder. The task reads it and never writes it. |
| `customEndpoint` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | One connection per registry named in `workingFile`. Each brings its own URL and credentials. |

## Outputs

None.

## Behaviour

1. Read `workingFile`. A missing file fails the task.
2. With `feedConnection` and `feedUrl` set, the one entry is for `feedUrl`, with the
   `feedConnection` credentials. Setting only one of the two, or `feedConnection` together
   with `customEndpoint`, fails the task.
3. Otherwise there is one entry per connection in `customEndpoint`, for the connection's URL.
   A connection whose URL is not a `registry=` or `@scope:registry=` of `workingFile` still
   gets its entry, with a warning: npm uses it wherever another file names that registry.
4. An entry is keyed by the registry URL in npm's `//host/path/` form: `:_authToken=` for a
   token, or `:username=` and `:_password=` (base64) for a user name and password.
5. The task writes a new user config to `Agent.TempDirectory`: the user config npm had
   (`NPM_CONFIG_USERCONFIG`, else `~/.npmrc`), then the entries. It sets the variable
   `NPM_CONFIG_USERCONFIG` to that file for the later steps of the job, so every npm they run
   reads it. `workingFile`, the project `.npmrc` and the agent user's `~/.npmrc` are not
   changed.
6. Running the task again adds to the earlier entries: the new file starts from the one the
   earlier step wrote. Several `.npmrc` files can share one step, since the entries are keyed
   by URL, not by file.
7. When the job ends, the agent empties `Agent.TempDirectory`, so no token stays on disk. The
   secret masker hides the tokens and passwords in the log.
8. The task does not set up a web proxy for npm. Set `HTTPS_PROXY` in the step `env:` when
   npm needs one.

## Examples

Authenticate the registries listed in a project `.npmrc`, then run gulp:

```yaml
steps:
  - task: NpmFeedAuth@1
    inputs:
      workingFile: web/.npmrc
      customEndpoint: npm-internal,npm-partner
  - script: npx gulp build
    workingDirectory: web
```

## Migrating

See [task-map](../migration/task-map.md).
