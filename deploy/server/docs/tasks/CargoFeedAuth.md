# CargoFeedAuth@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Feed credentials come from `package-feed` connections. Each connection holds a feed URL and a
> token. The platform hosts no feed service of its own.

## Purpose

Gives `cargo` the tokens it needs for the private registries named in a `config.toml` file.
Later `cargo` commands in the same job then fetch and publish crates without a login step.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Automatic demands | None. The task does not run `cargo` itself. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `feedConnection` | `federatedFeedConnection` | connection:package-feed | — | One `package-feed` connection | No | A single connection whose token the task assigns to every registry in `registryNames`. When it is set, the task ignores the other credential inputs. |
| `registryNames` | — | string | — | Comma-separated registry names | No | Registries from `configFile` that get the `feedConnection` token. Needs `feedConnection`. Cannot be combined with `cargoServiceConnections`. |
| `configFile` | — | filePath | — | — | Yes | The `config.toml` file that declares the registries. Give the file itself, for example `.cargo/config.toml`, not its folder. |
| `cargoServiceConnections` | — | connection:package-feed | — | Comma-separated `package-feed` connection names | No | One connection per registry in `configFile`. Each connection brings its own registry URL and token. |

## Outputs

None. The tokens reach `cargo` as secret job variables, described below.

## Behaviour

1. Read `configFile` and collect the registries it declares. A missing file fails the task.
2. With `feedConnection` and `registryNames` set:
   - Get a token from `feedConnection`.
   - Assign it to each registry in `registryNames`. A name that `configFile` does not declare
     fails the task.
   - Ignore `cargoServiceConnections`.
3. Otherwise, for each connection in `cargoServiceConnections`, find the registry in
   `configFile` whose index URL matches the connection URL, and assign the connection token to
   it. A connection that matches no registry: TBD (warning or failure).
4. Each token becomes a secret job variable named `CARGO_REGISTRIES_<NAME>_TOKEN`, where
   `<NAME>` is the registry name in upper case with `-` changed to `_`. `cargo` reads these
   variables in later steps. The secret masker hides the values in the log.
5. The task never writes a token into `configFile`.
6. With no credential input set, the task changes nothing and succeeds. Whether it also warns:
   TBD.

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
