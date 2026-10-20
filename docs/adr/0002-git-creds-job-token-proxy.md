# ADR 0002: Git credentials only on the server; agents fetch through a job-token proxy

> Status: design specification (Phase A). Not implemented yet.

This record explains how agents get source code without holding git credentials. It is for
anyone working on checkout, service connections or the git proxy.

**Status:** Accepted (2026-10-20)

## Context

- Pipelines check out the app repo (`checkout: self`) and template repos (`checkout: <alias>`).
- Git credentials (tokens, deploy keys) are configured per service connection: GitHub, GitLab,
  `ms-git-repos`, generic git.
- Agents run on many machines, some in production. Every credential copied to an agent widens the
  blast radius of a compromised host.
- Build tools that compute versions from git history need a real `.git` directory, not a source
  tarball.
- The compiler already keeps bare mirrors on the server to read `pipeline.yml` and pin refs to
  SHAs.

## Decision

- Git credentials are stored only on the server, encrypted (`service_connections.auth_enc`).
- The server keeps bare mirrors in `CI_GIT_CACHE_DIR` and exposes them through a smart-HTTP proxy
  at `/api/agent/v1/git/{dispatchId}/{alias}.git/...`, implemented with `git http-backend` over
  `net/http/cgi`.
- The proxy authenticates with the dispatch's **job token**. It serves `upload-pack` only (read),
  and only SHAs pinned in that run.
- The agent runs `git init`, then
  `git -c http.extraheader="AUTHORIZATION: bearer <jobToken>" fetch --depth=<fetchDepth> <proxyUrl> <sha>`,
  then `git checkout --force <sha>`.
- The job token is valid until `timeout_at + cancelTimeout` and is revoked when the dispatch
  completes.

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Copy connection tokens or deploy keys to agents | Long-lived credentials on every agent. A stolen agent can read every repo the token can. |
| Short-lived tokens minted by the git host per job | Not available on every host kind (generic git has none); scope rules differ per host. |
| Server sends a source tarball | No `.git`, so versioning tools and `git` commands in scripts break; no shallow or sparse options. |
| Agent clones directly from the git host anonymously | Only works for public repos. |

## Consequences

**Positive**

- Agents hold no git credentials. A leaked job token reads only that run's pinned SHAs and dies
  with the dispatch.
- Agents get a real `.git` with the requested depth, tags, filters and sparse checkout.
- Checkouts are reproducible: the SHA was pinned at compile time.
- Git host outages do not affect runs that are already compiled.

**Negative**

- The server is in the data path of every checkout; git traffic is its largest bandwidth
  consumer.
- Each server replica keeps its own mirror cache; behaviour when a replica lacks a pinned SHA is
  TBD (M6).
- The proxy must check the `want` lines of each `upload-pack` request against the allow-list,
  because fetch-by-SHA lets a client ask for any object. Fetch-by-SHA also needs git protocol v2
  or an `uploadpack.allow*SHA1InWant` setting on the mirror; verify in M6.
- No git LFS (`checkout.lfs` is rejected at compile time).
- Submodules work only when they live on a configured connection (URLs are rewritten to the
  proxy).
- `persistCredentials` writes the job token into `.git/config`; it expires with the dispatch.

## Revisit when

- Git proxy bandwidth limits server scale.
- LFS or submodules on unconfigured hosts become a requirement.
- Redeploys fail because a pinned template SHA no longer exists on the mirror (open item O3).
