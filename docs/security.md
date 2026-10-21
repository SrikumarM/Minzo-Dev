# Security

> Status: design specification (Phase A). Not implemented yet.

This document describes the platform's threat model and how secrets, tokens, transport, webhooks and YAML input are protected. It ends with a hardening checklist for operators and the process for reporting vulnerabilities.

Related: [rbac.md](rbac.md), [agents.md](agents.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md), [environments-and-approvals.md](environments-and-approvals.md), [configuration.md](configuration.md), [architecture.md](architecture.md), [git-hosts.md](git-hosts.md).

## Contents

- [Design principles](#design-principles)
- [Threat model](#threat-model)
- [Secret handling end to end](#secret-handling-end-to-end)
- [Transport and TLS](#transport-and-tls)
- [Token types and lifetimes](#token-types-and-lifetimes)
- [Webhook verification](#webhook-verification)
- [YAML resource limits](#yaml-resource-limits)
- [Hardening checklist for operators](#hardening-checklist-for-operators)
- [Reporting a vulnerability](#reporting-a-vulnerability)
- [Open items](#open-items)

## Design principles

- **Pull, never push.** Agents make outbound HTTPS calls only. The server holds no SSH keys or remote-management passwords for targets (ADR 0001).
- **Credentials stay on the server.** Git credentials and object-storage credentials never reach agents. Agents use a job-token git proxy and presigned URLs (ADR 0002, ADR 0003).
- **Gates live on the server.** Environment checks and the redeploy guard are server-side. A YAML edit cannot remove them (ADR 0004, ADR 0005).
- **Least data per job.** A job receives only the secrets and connections it references.

ADRs: [adr/](adr/).

## Threat model

| Threat | Mitigation |
|---|---|
| Rogue agent registers | Registration tokens are hashed, scoped to pools and environments, expire, have a maximum number of uses, and can be revoked. A per-token flag holds new agents `enabled=false` until an admin approves them |
| Agent secret stolen | The secret is stored hashed. An admin can disable or delete the agent. Rotate it with `ci-agent configure`. The secret is never valid for git or object storage |
| Job token reused | Scoped to one dispatch, its pinned SHAs and its artifacts. Expires at the job timeout. Revoked on complete |
| Webhook spoofed | Per-connection secret, constant-time compare, replay window (delivery id cache, 10 min) |
| YAML bomb | Limits: 100 files, depth 100, 20 MB, alias expansion cap, expression length cap |
| Gate bypassed through YAML | Checks live on the environment. Required-template check. The redeploy guard is server-side |
| Secret leaks into logs or storage | Two-pass masking. No automatic env mapping. Never in the plan, timeline or audit log. Encrypted at rest |
| Privilege escalation | RBAC on every route. Self-approval blocked. Audit log for every privileged action |
| Remote-login credentials | Gated tasks (SSH, WinRM, remote PowerShell) are rejected at compile time unless `CI_ALLOW_REMOTE_LOGIN_TASKS=true`; their `ssh`/`winrm` connections are encrypted like every connection |
| Job token sent to third parties | `HttpRequest@1` and `FunctionInvoke@1` default headers never include `System.AccessToken`; callback mode uses a single-use, step-scoped token |
| Transport interception | TLS required (`CI_TLS_CERT` / `CI_TLS_KEY`, or a reverse proxy). The agent refuses `http://` unless `--insecure-dev` |
| Agent pushes to git through the proxy | The proxy serves `upload-pack` only. `receive-pack` is refused |
| Agent fetches code it should not see | The proxy serves only SHAs pinned in the run |
| Artifact replaced after build | Insert-only rows with a trigger. sha256 verified on every download. Bucket versioning and object lock recommended |
| Unsafe XML transform | `ConfigTransform@1` rejects `xdt:Import` unless `CI_ALLOW_UNSAFE_XDT=true` |
| Job code runs on targets | Anyone who can change the YAML that deploys to an environment can run code on its targets. `branch_control` and `required_template` limit which YAML may deploy; `approval` adds a human |
| Git host token over-scoped | Each connection token has only the scopes in [git-hosts.md](git-hosts.md#71-tokens): read, plus commit-status write when `reportStatus` is on. Tokens are limited to the connected repositories. Classic GitHub `repo` tokens and personal GitLab `api` tokens are not recommended. The compiler rejects a step that references a connection with `reportStatus` on or `triggerMode` `poll` or `both`, so that token never reaches a job, even from YAML a pull request author edited. Pipeline steps that call the host use a separate connection |
| Secret leaks through a status description | Status descriptions come from fixed templates ([git-hosts.md](git-hosts.md#51-what-is-reported)). They never contain variable values, parameters or log text |
| Webhook path exposed through a DMZ | The proxy publishes only `POST /api/hooks/`, allows only the host's source addresses, caps the body, forwards over TLS and logs no headers ([git-hosts.md](git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)). The server still verifies every delivery. Where no inbound path is allowed, use `poll` mode: it rejects every delivery |
| Required check forged or bypassed | `statusName` is unique per host repository, so two pipelines never write one check. Pull request results outrank other runs on their head commit, and when several pull requests share it the worst result is posted ([git-hosts.md](git-hosts.md#53-one-status-when-several-runs-share-a-commit)). On `ms-git-repos`, a pull request status is posted only while its commit is the pull request's head ([git-hosts.md](git-hosts.md#54-delivery-through-an-outbox)). Pull request path filters use the whole pull request diff, so a later push to an excluded path cannot turn a failed check green ([git-hosts.md](git-hosts.md#34-polling-compared-with-webhooks)). An expired approval in a pull request run reports failure ([git-hosts.md](git-hosts.md#52-when-statuses-are-posted)). On `ms-git-repos`, the policy's Authorized account is the connection's account and the policy resets on new changes; whether the reset applies to a status without an iteration is TBD ([TD-31](tech-debt.md#register)). Limits: on GitHub and GitLab, any account with status write access can post the same check name, and a pull request can change the YAML that checks it ([git-hosts.md](git-hosts.md#72-requiring-the-check)) |

## Secret handling end to end

```mermaid
flowchart LR
    A[Admin enters secret<br/>variable group / connection] -->|AES-256-GCM| B[(PostgreSQL<br/>value_enc / auth_enc)]
    B -->|only secrets the job references| C[JobMessage over TLS]
    C --> D[Agent memory]
    D -->|explicit env: mapping only| E[Step process]
    E --> F[stdout / stderr]
    F --> G[Agent masker<br/>pass 1]
    G --> H[Server scrubber<br/>pass 2]
    H --> I[(log_lines)]
```

### 1. At rest

- Secret variable values (`is_secret`), connection auth and webhook secrets are encrypted with **AES-256-GCM**.
- The master key comes from `CI_MASTER_KEY`: 32 bytes, base64. A KMS is a later option.
- Secrets set at runtime (`##ci[task.setvariable …;isSecret=true]`) are stored encrypted in `run_variables`.

### 2. Delivery to the job

- A JobMessage carries only the secrets its job references: variable groups linked to the pipeline, plus the connections its steps use. A connection that reports status or polls is never one of them ([git-hosts.md](git-hosts.md#71-tokens)).
- Secrets are never written to the plan, the timeline or the audit log.
- Secure files (`SecureFileDownload@1`) go to the agent temp folder and are deleted at job end.

### 3. Into the step

Secrets are **never** mapped into the environment automatically. Map each one explicitly:

```yaml
- bash: ./scripts/linux/docker-deploy.sh "$IMAGE"
  env:
    REGISTRY_TOKEN: $(REGISTRY_TOKEN)   # explicit; without this line the step cannot see it
```

Non-secret variables are mapped automatically: uppercase, `.` becomes `_`. Names that start with `secret` are rejected. See [variables.md](variables.md).

Plugin tasks receive secrets as `CI_SECRET_<NAME>`. The SDK deletes them from the process environment when it loads. See [plugin-sdk.md](plugin-sdk.md).

### 4. Masking, pass 1: agent

- The masker uses Aho-Corasick over every secret value, **plus its base64 and URL-encoded forms**.
- Secrets added at runtime (`isSecret=true`, `task.setsecret`) take effect at once, for the following lines.
- Logs are processed line by line, so a secret is never split across two batches.
- Every match becomes `***`.

```
$ echo "token=$REGISTRY_TOKEN"            # value: s3cr3t-Value
token=***
$ echo -n "$REGISTRY_TOKEN" | base64      # czNjcjN0LVZhbHVl
***
```

### 5. Masking, pass 2: server

Before every `log_lines` insert, the server runs the same masker with the project's secrets plus the run's secret `run_variables`. If an agent misses a value (for example an old agent version), it is still scrubbed before storage.

## Transport and TLS

- TLS is required. Either the server terminates it with `CI_TLS_CERT` and `CI_TLS_KEY`, or a reverse proxy in front of it does. Default listen address: `:8443` (`CI_LISTEN`).
- The agent refuses an `http://` server URL unless `--insecure-dev` is set. Never use that flag outside development.
- Agents need outbound HTTPS to:
  - the server (`CI_PUBLIC_URL`)
  - the object-storage endpoint, for presigned artifact URLs
- Agents need no inbound ports.
- Session cookies are `Secure`, so they are never sent over plain HTTP.

## Token types and lifetimes

| Token | Format | Issued by | Used for | Stored as | Lifetime | Revocation |
|---|---|---|---|---|---|---|
| Registration token | `rt_…` | Admin, `POST /api/regtokens` | `ci-agent configure` only | Hash | Until `expires_at` or `max_uses` | `revoked` flag |
| Agent secret | opaque | Server, at `/register` | `Authorization: Bearer` on the agent API | Hash (`agents.secret_hash`); plain in the agent's `credentials.json` | Until rotated by `configure` or the agent is deleted | Disable or delete the agent; rotate |
| Job token | `jt_…` | Server, at claim | `X-Job-Token` on job-scoped agent calls; git proxy auth | Hash (`dispatches.job_token_hash`) | Until `timeout_at + cancelTimeout` | On complete; watchdog revokes tokens of finished dispatches |
| Session | cookie | Server, at login | SPA calls | Row in `sessions` | 12 h idle; `CI_SESSION_TTL` | Logout; expiry |
| API token | opaque | User | `Authorization: Bearer` on `/api/*` | Hash (`api_tokens.token_hash`) | Optional `expires_at` | Delete the token |
| Presigned URL | URL | Server, at presign | One PUT or GET of one object | Not stored | Short (value TBD) | Expiry |
| Webhook secret | per connection | Admin | Verify webhook deliveries | AES-GCM (`webhook_secret_enc`) | Until changed | Change the connection |

A job token covers one dispatch, the SHAs pinned in its run, and its artifacts. It is not valid for another dispatch.

## Webhook verification

`POST /api/hooks/{connectionId}` has no session. The server verifies each delivery with the secret of that connection, using a constant-time compare.

| Connection kind | Verification | Delivery id (replay cache) |
|---|---|---|
| `github` | `X-Hub-Signature-256: sha256=<hex>`. HMAC-SHA256 of the raw body with the webhook secret | `X-GitHub-Delivery` |
| `gitlab` | `X-Gitlab-Token: <secret>`. Compared with the stored secret | `X-Gitlab-Event-UUID` |
| `ms-git-repos` | Basic auth credentials, or a custom header with a shared secret, configured on the connection | TBD |
| `generic-git` | HMAC-SHA256 of the raw body, in a signature header | TBD |

- **Replay window.** Delivery ids are cached for 10 minutes. A repeated id inside that window is acknowledged and ignored.
- A failed verification returns `401 unauthorized` and creates no run.
- Use a different, random secret per connection.
- A connection without a webhook secret never accepts a delivery.
- In `poll` mode, the endpoint rejects every delivery for that connection with `401 unauthorized` ([git-hosts.md](git-hosts.md#2-trigger-modes)).
- **DMZ.** When the git host cannot reach the server, publish only this path through a DMZ reverse proxy ([git-hosts.md](git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)). The proxy's address allowlist is a second layer. The server still verifies every delivery.

The connection kind identifier `ms-git-repos` is pending open item O2.

## YAML resource limits

The compiler rejects input that exceeds these limits, with a diagnostic:

| Limit | Value |
|---|---|
| Template files per run | 100 |
| Template nesting depth | 100 |
| Total YAML size | 20 MB across all files of a run |
| YAML alias expansion | 10,000 nodes produced by aliases per run |
| Expression length | 10,000 characters |
| Expanded tree | 100,000 nodes after expansion |
| Expanded text | 20 MB of scalar text, counted while it is produced |
| Expression functions | 20 MB of text read and built per compile |
| Expansion steps | 1,000,000 `each` iterations and `${{ }}` evaluations |
| Jobs per stage | 256 |
| `PowerShellScript@1` inline `script` | 20000 characters |

Alias expansion past its cap is rejected while parsing, at the alias that passed it. The other
limits stop the compile as soon as they are passed, so an oversized pipeline is never fully built.

## Hardening checklist for operators

**Server**

- [ ] TLS on, with a certificate your agents trust. No `--insecure-dev` anywhere outside development.
- [ ] `CI_MASTER_KEY` generated from a secure random source (`openssl rand -base64 32`). Store it apart from database backups, and back it up: without it, stored secrets cannot be decrypted.
- [ ] PostgreSQL reached over TLS, with a dedicated least-privilege user. Encrypt database backups.
- [ ] The server's own host and environment variables readable by the service account only.
- [ ] `CI_ALLOW_UNSAFE_XDT` unset.
- [ ] `CI_LOG_RETENTION_DAYS` set to your policy.

**Object storage**

- [ ] A dedicated bucket, not public.
- [ ] Bucket versioning and object lock on.
- [ ] Credentials for the server only, preferably an instance role. No storage keys on agents.
- [ ] Agents allowed to reach the storage endpoint over HTTPS (for presigned URLs), nothing more.

**Access**

- [ ] Few admins. Name every account; do not share the bootstrap admin.
- [ ] API tokens with an expiry. Review `last_used_at` and delete stale tokens.
- [ ] Release Managers separate from the people who write the pipelines, where the team is large enough.

**Environments**

- [ ] `production` has `branch_control`, `required_template`, `approval` and `exclusive_lock`, in that order.
- [ ] `approval` with `allowRequester: false` and `minApprovals` of at least 1.
- [ ] Templates pinned to tags (`refs: ["refs/tags/v*"]`), and the template repository protected on the git host.

**Agents**

- [ ] Registration tokens: short expiry, tight `max_uses`, scoped pools and environments, hold-until-enabled for production. Revoke after the rollout.
- [ ] On Linux, cloud-init shreds the token file (`deploy/cloud-init.yaml` does). On Windows, the token stays in instance user-data, so keep its expiry short.
- [ ] Separate pools for builds and for production targets. Pull-request builds run code from the PR author; never let them run on production pools.
- [ ] No `mapDockerSocket` on shared agents: it is equivalent to root on the host.
- [ ] `credentials.json` permissions as installed (`0600` root on Linux; SYSTEM and Administrators on Windows).
- [ ] Disable or delete agents of decommissioned hosts.

**Webhooks and connections**

- [ ] A unique random webhook secret per connection.
- [ ] Git host tokens with only the scopes in [git-hosts.md](git-hosts.md#71-tokens): read, plus commit-status write when `reportStatus` is on.
- [ ] A separate connection for pipeline steps that call the git host. The compiler rejects steps that reference the polling and status connection.
- [ ] A DMZ proxy, if used, publishes only `POST /api/hooks/`, allows only the host's source addresses and verifies the server's certificate ([git-hosts.md](git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)).

**Monitoring**

- [ ] Alert on `access.denied`, `auth.login_failed` bursts, `regtoken.create`, `environment.checks.update` and `agent.register` in the audit log.

## Reporting a vulnerability

Report suspected vulnerabilities privately. Do **not** open a public issue.

- Contact: **TBD** (a security contact address and a `SECURITY.md` at the repository root are still to be decided).
- Include: affected version, a description, reproduction steps, and impact.
- Acknowledgement and fix timelines: **TBD**.

## Open items

- **TBD:** security contact, `SECURITY.md`, disclosure timelines.
- **TBD:** rotation procedure for `CI_MASTER_KEY` (re-encryption of stored secrets).
- **TBD:** presigned URL lifetime.
- **TBD:** the verification header name for `generic-git`, the delivery id source for `ms-git-repos` and `generic-git`, and the identifier of the `ms-git-repos` kind (O2).
- **TBD:** secrets policy for pull requests from forks (`System.PullRequest.IsFork`).
- **TBD:** minimum secret length for masking (very short values cause over-masking).
- **TBD:** what `System.AccessToken` / `CI_ACCESS_TOKEN` contains (assumed: the job token) and what it may call.
- **TBD:** the service account the agent runs as.
- **TBD:** whether GitLab needs the Maintainer role to post statuses on protected branches. Developers reportedly get `403` ([git-hosts.md](git-hosts.md#11-open-items)).
- **TBD:** the source address ranges of the `ms-git-repos` cloud host, for the DMZ allowlist ([git-hosts.md](git-hosts.md#11-open-items)).
- **TBD:** whether the `ms-git-repos` policy reset applies to a pull request status posted without an iteration ([TD-31](tech-debt.md#register)).
- Tracked in [tech-debt.md](tech-debt.md): TD-03 (masking gaps for partial or transformed secrets and `##ci` command payloads), TD-07 (master key from an environment variable, no KMS or rotation), TD-05 (bundled node24 past end-of-life).
