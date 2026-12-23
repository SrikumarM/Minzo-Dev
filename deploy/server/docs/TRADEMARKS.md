# Trademarks and naming

> Status: implemented in v1. The tests in `internal/lint/` enforce the rules below.

This page states the platform's position on third-party names and sets the naming rules every
contributor follows. Read it before you name a task, variable, YAML key, environment variable or
UI label.

## Statement

- The platform's pipeline language uses a stage / job / step / deployment YAML style, a template
  system, an expression syntax and deployment strategies that are widely known in the CI/CD
  field. These concepts are **implemented independently** from the platform's own specification
  ([docs/yaml-reference.md](yaml-reference.md)). No code, documentation text or SDK is copied
  from any third-party product.
- All product names, logos and trademarks mentioned anywhere in this repository belong to their
  respective owners. Technology names (for example PowerShell, IIS, Docker, .NET, Git,
  PostgreSQL, GitHub, GitLab) are used only to describe what a feature operates on or connects
  to.
- The platform is **not affiliated with, sponsored by or endorsed by any CI/CD vendor**.
- The platform's own name is **Minzo Dev** (ADR 0032). The
  binary names `minzo-server`, `minzo-client`, `minzo-migrate` and module path `minzo.dev/minzo` carry
  no trademark claim.

## Naming rules for contributors

| Rule | Detail |
|---|---|
| No foreign CI brand | No third-party CI product name, brand, abbreviation or SDK name in code identifiers, YAML keys, task names, variables, environment variables, docs or UI. The exact banned-word list is the regex in `internal/lint/brand_test.go`, built from word fragments so the test file never matches itself. |
| Technology names allowed | A task may name the technology it operates on: `PowerShell`, `IIS`, `Docker`, `DotNet`, `NuGet`, `Npm`, `Maven`, `MSBuild`. The cloud providers `AWS`, `Azure` and `OCI` may appear as plain-text labels and option values for the `cloud` connection kind, never as logos (AWS Trademark Guidelines §13). This is descriptive use, not branding. |
| Interop names only where unavoidable | A git-host connection kind needs an identifier: `ms-git-repos` (final spelling is open item O2). The identifier is not a product name, so the lint allows it anywhere. Only `internal/server/gitprovider/kinds.go` may name the host product itself. |
| Own docs | Every document is written fresh. Nothing is copied from third-party documentation (including CC-BY licensed text) or SDKs. |
| License hygiene | `LICENSE` (Apache-2.0), `NOTICE`, an SPDX header on every source file, and this page. Allowed licenses: Apache-2.0, MIT, BSD, ISC. `internal/lint/license_test.go` checks every linked Go module, and `internal/lint/npm_license_test.go` checks every package in `web/package-lock.json` (MIT, ISC, Apache-2.0, BSD-2-Clause or BSD-3-Clause; an `OR` expression passes when one side does). Two exceptions (ADR 0024): a font package under `@fontsource-variable/` may carry OFL-1.1, and the build-only packages `lightningcss` (MPL-2.0) and `tslib` (0BSD) are allowed while they stay build-only. Both fail `make test` when a license is outside the list, or when `NOTICE` does not name a module or a package bundled into the web UI. They need no network and no tool. |
| Enforced by test | `internal/lint/brand_test.go` walks the repo and fails on the banned-word regex, case-insensitive except for its camelCase clause. `internal/lint/spdx_test.go` fails on a source file without the SPDX header: `.go`, `.sh`, `.ps1`, `.yml`, `.yaml`, Dockerfiles and the `Makefile`, and the web UI's `.js`, `.jsx`, `.mjs`, `.css` and `.html`, with the header in that language's comment on line 1, or on line 2 after a shebang, `#cloud-config` or `<powershell>`. Files under `testdata/` are exempt. Both skip `.git/`, `bin/`, the generated `web/dist/` and binary files. |

## Where third-party names may appear

Only these places may name the third-party pipeline format that `minzo-migrate` converts:

| Path | Why |
|---|---|
| `tools/migrate/` | The converter must read the foreign file names, logging commands, variables and task names. |
| [docs/migration/](migration/README.md) | Users need the mapping to migrate. |
| `internal/server/gitprovider/kinds.go` | It names the product behind the `ms-git-repos` kind, and holds the label the web UI, the messages and the Guide show for it (`MSGitLabel`). |

The brand lint test excludes `tools/migrate/`, `internal/server/gitprovider/kinds.go` and
`docs/migration/`. It does **not** exclude this page, so this page names no product.

## Examples

| Instead of | Write |
|---|---|
| A task named after a vendor product | A task named after what it does or the technology it drives: `IISSiteDeploy@1`, `ArtifactPublish@1` |
| A vendor-specific variable prefix | The platform's prefixes: `Build.*`, `System.*`, `Agent.*`, `MZ_*` (see [variables.md](variables.md)) |
| A vendor logging prefix | `##mz[area.action ...]` (see [logging-commands.md](logging-commands.md)) |
| A vendor default pipeline file name | `pipeline.yml` |
