# CargoFeedAuth@1

> Status: implemented after v1, in batch T3-3 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token, or a user name and password. The platform hosts no feed service of its own.

## Purpose

Gives `cargo` the tokens it needs for the private registries named in a `config.toml` file.
Later `cargo` commands in the same job then fetch and publish crates without a login step.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run `cargo` itself. |
| Tool versions | `cargo` 1.74 or later, which reads registry tokens from the environment and sends them to sparse registries that set `auth-required`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose token the task assigns to every registry in `registryNames`. Needs `registryNames`. |
| `registryNames` | — | string | — | Comma-separated registry names | No | Registries from `configFile` that get the `feedConnection` token. `crates-io` names the default registry. Needs `feedConnection`. Cannot be combined with `cargoServiceConnections`. |
| `configFile` | — | filePath | — | — | Yes | The `config.toml` file that declares the registries. Give the file itself, for example `.cargo/config.toml`, not its folder. |
| `cargoServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | One connection per registry in `configFile`. Each connection brings its own registry index URL and token. |

## Outputs

None. The tokens reach `cargo` as job environment variables, described below.

## Behaviour

1. Read `configFile` and collect the registries it declares: the `index` of each
   `[registries.<name>]` table, and each `<name> = { index = "..." }` line of a
   `[registries]` table. A missing file fails the task. The task reads a subset of TOML: one
   key per line, and strings without escape sequences
   ([TD-185](../tech-debt.md#register)).
2. With `feedConnection` and `registryNames` set:
   - Assign the `feedConnection` token to each registry in `registryNames`. A name that
     `configFile` does not declare fails the task, except `crates-io`.
   - Setting only one of the two, or the pair together with `cargoServiceConnections`, fails
     the task.
3. Otherwise, for each connection in `cargoServiceConnections`, find every registry in
   `configFile` whose index URL is the connection URL (ignoring a `sparse+` prefix, case and a
   trailing `/`), and assign the connection token to it. A connection that matches no registry
   fails the task, since its token would reach nothing.
4. Each token becomes a job environment variable named `CARGO_REGISTRIES_<NAME>_TOKEN`, where
   `<NAME>` is the registry name in upper case with `-` changed to `_`; `crates-io` sets
   `CARGO_REGISTRY_TOKEN`. `cargo` reads these variables in later steps. A connection with a
   user name and password gives the value `Basic <base64 of user:password>`, which `cargo`
   sends as the `Authorization` header as it is. The secret masker hides the values in the log.
   Next to each token the task sets `CARGO_REGISTRIES_<NAME>_CREDENTIAL_PROVIDER` (or
   `CARGO_REGISTRY_CREDENTIAL_PROVIDER`) to `cargo:token`, the provider that reads the
   variable. `cargo` refuses a registry with `auth-required` without a named provider. This
   replaces a provider that `configFile` names for the registry.
5. The task never writes a token into `configFile`.
6. With no credential input set, the task changes nothing and succeeds with a warning.

## Examples

Authenticate one private registry through its own connection:

```yaml
steps:
  - task: CargoFeedAuth@1
    inputs:
      configFile: .cargo/config.toml
      cargoServiceConnections: crates-internal
  - script: cargo build --release --locked
```

Use one connection for two registries:

```yaml
steps:
  - task: CargoFeedAuth@1
    inputs:
      configFile: $(Build.SourcesDirectory)/.cargo/config.toml
      feedConnection: shared-crates
      registryNames: tools,libs
  - script: cargo publish --registry libs
```

## Migrating

See [task-map](../migration/task-map.md).
