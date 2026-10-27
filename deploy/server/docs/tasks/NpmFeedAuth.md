# NpmFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T2. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Adds credentials for private npm registries to an `.npmrc` file for the rest of the job. Tools
that call npm themselves, such as gulp, Grunt or a plain `script` step, then reach those
registries. Do not use it together with `NpmCli@1`, which handles its own credentials.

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
| `workingFile` | — | filePath | — | — | Yes | The `.npmrc` file to update. Give the file itself, for example `packages/web/.npmrc`, not its folder. |
| `customEndpoint` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | One connection per registry named in `workingFile`. Each brings its own URL and token. |

## Outputs

None.

## Behaviour

1. Read `workingFile`. A missing file fails the task.
2. Keep a copy of the file, so the agent can put it back when the job ends.
3. With `feedConnection` and `feedUrl` set, append an auth entry for `feedUrl` with the
   `feedConnection` token. Nothing else is configured.
4. Otherwise, for each registry entry in `workingFile`, find the connection in
   `customEndpoint` whose URL matches it, and append an auth entry with its token. A registry
   with no matching connection gets no credentials.
5. Auth entries use the `//host/path/:_authToken=` form, or user and password when the
   connection holds those.
6. When the job ends, the agent restores the copy from step 2, so no token stays on disk.
7. Several `.npmrc` files need one task step each.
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
