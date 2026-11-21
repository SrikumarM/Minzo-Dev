# ADR 0002: Git credentials only on the server; agents fetch through a job-token proxy

> Status: the server side (sealed connection credentials, the mirrors and the git proxy) is
> implemented in milestone M6 (`internal/server/gitprovider`, `internal/server/gitproxy`). The
> agent's checkout is implemented in M8 (`internal/agent/executor`).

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

- Git credentials are stored only on the server, encrypted (`connections.auth_enc`).
- The server keeps bare mirrors in `MZ_GIT_CACHE_DIR` and exposes them through a smart-HTTP proxy
  at `/api/agent/v1/git/{dispatchId}/{alias}.git/...`, implemented with `git http-backend` over
  `net/http/cgi`.
- The proxy authenticates with the dispatch's **job token**. It serves `upload-pack` only (read),
  and only SHAs pinned in that run.
- The agent runs `git init`, then
  `git fetch --no-tags --depth=<fetchDepth> <proxyUrl> <sha>`, then
  `git checkout --force --detach <sha>`. The header `AUTHORIZATION: bearer <jobToken>` reaches git
  as `http.extraheader` through `GIT_CONFIG_*` environment variables, never as an argument
  ([api/agent-protocol.md](../api/agent-protocol.md#git-smart-http-proxy)).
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
- Agents get a real `.git` with the requested depth and sparse checkout.
- Checkouts are reproducible: the SHA was pinned at compile time.
- Git host outages do not affect runs that are already compiled, as long as the replica that
  serves the checkout already holds the pinned commits
  ([ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md)).

**Negative**

- The server is in the data path of every checkout; git traffic is its largest bandwidth
  consumer.
- Each server replica keeps its own mirror cache; a replica that lacks a pinned SHA fetches it
  from the host first ([ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md)).
- The proxy must check the `want` lines of each `upload-pack` request against the allow-list,
  because fetch-by-SHA lets a client ask for any object. It requires protocol v2, answers
  `ls-refs` with an empty list, and passes only a fixed list of fetch arguments. The mirror does
  not set `uploadpack.allowAnySHA1InWant`: protocol v2 ignores it, so the proxy's checks are the
  only control ([ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md)).
- No partial clone: the proxy refuses a `filter` argument. It also drops `include-tag`, so a
  checkout gets no tags.
- No git LFS (`checkout.lfs` is rejected at compile time).
- Submodules work only when they live on a configured connection (URLs are rewritten to the
  proxy).
- `persistCredentials` writes the job token into `.git/config`; it expires with the dispatch.

## Revisit when

- Git proxy bandwidth limits server scale.
- LFS or submodules on unconfigured hosts become a requirement.
- Redeploys fail because a pinned template SHA no longer exists on the mirror (open item O3).
