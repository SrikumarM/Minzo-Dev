# ADR 0032: Minzo Dev is the product name

> Status: Accepted 2026-10-30. Names restated 2026-11-22, when the compatibility surface this ADR
> originally preserved was removed.

## Decision

The product is **Minzo Dev**. User-facing prose and the web wordmark use that spelling. Released
programs are `minzo-client`, `minzo-server` and `minzo-migrate`; service, account, image and
configuration-directory identifiers that must be lower case use `minzo`.

One name reaches every surface, with no alias for any earlier one:

| Surface | Name |
|---|---|
| Go module path | `minzo.dev/minzo` |
| Environment settings | `MZ_*` |
| Build log commands | `##mz[...]` |
| Container and network prefix | `mz_<install>_<dispatch>` |
| Container labels | `mz.agent`, `mz.dispatch` |
| Session and OIDC cookies | `__Host-mz_session`, `__Host-mz_oidc` |
| CSRF header | `X-Requested-With: minzo` |
| Notify channels | `mz_dispatch`, `mz_run` |
| Prometheus metrics | `mz_*` |
| Credential prefixes | `mzt_`, `mz_`, `mzs_`, `mza_`, `mzj_` |
| Download names | `minzo-client-linux-amd64`, `minzo-client-windows-amd64.exe` |
| Server folders | `/usr/share/minzo/agents`, `/var/lib/minzo/git`, `/var/lib/minzo/backups` |
| Agent config folder | `/etc/minzo`, `C:\ProgramData\minzo`, `~/minzo` |

The first named release is 1.0.0. Build scripts may override that version and stamp the same value
into the CLI output and Windows VERSIONINFO resource.

## Consequences

Nothing is accepted under an earlier name. There is no download alias, no second credential prefix,
no second backup format and no folder the agent falls back to, so each of those paths is one path
and the authentication and decryption code has one set of inputs to get right.

The cost is that no credential, backup or installed agent predating these names works. That cost
was taken deliberately while nothing had been deployed from this repository: every token is
re-issued, every agent re-registered, and any backup already taken is discarded.

An operator upgrading an installation would have had no supported path. None existed to serve.
