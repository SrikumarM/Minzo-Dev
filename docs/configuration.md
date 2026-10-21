# Configuration

> Status: design specification (Phase A). Not implemented yet.

This page lists every setting of `ci-server` and `ci-agent`: server environment variables, agent
`configure` flags, file locations and TLS. It is for operators who install and run the platform.

## Server

### Commands

| Command | Purpose |
|---|---|
| `ci-server serve` | Run the server (API, webhooks, agent API, UI; scheduler when leader). |
| `ci-server migrate` | Apply the embedded SQL migrations from `migrations/`. Whether `serve` also migrates on start is TBD (M4). |
| `ci-server bootstrap-admin --username admin` | Create the first admin. Prints a one-time password. |
| `ci-server task import <dir\|zip>` | Validate a plugin `task.yaml`, store the bundle in object storage, register the task. See [plugin-sdk.md](plugin-sdk.md). |

### Environment variables

| Variable | Default | Required | Description |
|---|---|---|---|
| `CI_DATABASE_URL` | — | Yes | PostgreSQL connection string. Put TLS options (`sslmode`) here. |
| `CI_LISTEN` | `:8443` | No | Listen address. |
| `CI_PUBLIC_URL` | — | Yes | External base URL, for example `https://ci.example.internal`. Used in UI links, in URLs handed to agents (git proxy), and for webhook URLs on git hosts. |
| `CI_TLS_CERT` | empty | No* | Path to the TLS certificate (PEM). |
| `CI_TLS_KEY` | empty | No* | Path to the TLS private key (PEM). |
| `CI_MASTER_KEY` | — | Yes | Secrets master key: 32 random bytes, base64. Encrypts secret variables and connection auth with AES-256-GCM. |
| `CI_S3_ENDPOINT` | empty | No | S3-compatible endpoint URL. Empty means the default service endpoint. |
| `CI_S3_BUCKET` | — | Yes | Bucket for artifacts, plugin bundles and `PipelineCache@1` entries. |
| `CI_S3_REGION` | — | Depends on the storage service | Bucket region. |
| `CI_GIT_CACHE_DIR` | `/var/lib/ci/git` | No | Bare git mirrors. Per replica. Needs space for every connected repo. |
| `CI_GIT_POLL_WORKERS` | `4` | No | Concurrent git host polls per replica, for connections with `triggerMode` `poll` or `both`. See [git-hosts.md](git-hosts.md#35-interval-and-rate-limits). |
| `CI_EXTERNALS_DIR` | TBD (M12) | No | Downloads served to agents: `mingit-x64.zip` (v1); `node24-linux-x64.tar.gz`, `node24-win-x64.zip` (post-v1, plugin tasks). Filled by `tools/fetch-externals.sh`. |
| `CI_LOG_RETENTION_DAYS` | TBD (M8) | No | Days to keep `log_lines` rows. |
| `CI_ALLOW_REMOTE_LOGIN_TASKS` | `false` | No | When `true`, the compiler accepts Gated tasks (SSH, WinRM and other remote-login tasks; `CloudFileCopy@1` with `CloudVMs`). Called `allowRemoteLoginTasks` in the task docs. Changing it is audited. |
| `CI_HEARTBEAT_TIMEOUT` | `45s` | No | An agent with no heartbeat for this long is marked offline and its running dispatches fail with `AgentLost`. |
| `CI_SESSION_TTL` | `12h` | No | UI session lifetime (idle timeout). |

\* TLS is required on every connection. Set both `CI_TLS_CERT` and `CI_TLS_KEY`, or terminate TLS
at a reverse proxy in front of the server. See [TLS](#tls).

**Object storage credentials** are not platform variables. The S3 client reads the standard SDK
environment variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`) or an
instance role. Only the server needs them; agents use presigned URLs
([ADR 0003](adr/0003-presigned-object-storage-urls.md)).

Example server environment file:

```sh
CI_DATABASE_URL=postgres://ci:change-me@postgres:5432/ci?sslmode=require
CI_LISTEN=:8443
CI_PUBLIC_URL=https://ci.example.internal
CI_TLS_CERT=/etc/ci/tls/server.crt
CI_TLS_KEY=/etc/ci/tls/server.key
CI_MASTER_KEY=REPLACE_ME
CI_S3_ENDPOINT=https://objects.example.internal
CI_S3_BUCKET=ci-artifacts
CI_S3_REGION=us-east-1
CI_GIT_CACHE_DIR=/var/lib/ci/git
CI_GIT_POLL_WORKERS=4
CI_HEARTBEAT_TIMEOUT=45s
CI_SESSION_TTL=12h
```

Generate the master key once and store it in your secret manager:

```sh
openssl rand -base64 32
```

> Losing `CI_MASTER_KEY` makes every stored secret and connection credential unreadable. Key
> rotation is not designed yet ([tech-debt.md](tech-debt.md)).

### Other switches

| Variable | Default | Where it is read | Description |
|---|---|---|---|
| `CI_ALLOW_UNSAFE_XDT` | `false` | `ConfigTransform@1` on the agent. Whether it is an agent environment variable or a pipeline variable is TBD (M12). | When `true`, allows `xdt:Import` in XML transforms. See [tasks/ConfigTransform.md](tasks/ConfigTransform.md). |

### Values fixed by the design

These values have no setting in v1. They are listed so operators know what to expect.

| Value | Setting |
|---|---|
| Agent heartbeat interval | 10 s (sent to the agent at registration as `heartbeatSeconds`) |
| Long-poll wait | 30 s (sent as `pollWaitSeconds`) |
| Watchdog interval | 15 s |
| Scheduler tick | 2 s, plus `LISTEN/NOTIFY` |
| Queued dispatch pinned to an offline agent | Fails after 5 min |
| Webhook replay window | 10 min (delivery-id cache) |
| Login rate limit | 5 attempts per minute per user and per IP |
| Template limits | 100 files, depth 100, 20 MB |
| Job timeout | `timeoutInMinutes` default 60; 0 means the maximum, 360 |
| Job cancel timeout | `cancelTimeoutInMinutes` default 5 |
| Artifact retention | Redeploy sources and the last N successful runs are kept; others are pruned after X days. N, X and their settings are TBD (M9). |

## Agent

### Commands

| Command | Purpose |
|---|---|
| `ci-agent configure ...` | Register with the server and write the local config. Flags below. |
| `ci-agent run` | Run in the foreground (containers, debugging). |
| `ci-agent service install` | Windows: SCM service `ci-agent`, automatic (delayed) start. Linux: writes `/etc/systemd/system/ci-agent.service`. |
| `ci-agent service uninstall` | Remove the service. |
| `ci-agent version` | Print the agent version. |

### `configure` flags

```sh
ci-agent configure --url https://ci.example --token rt_xxx --pool windows-iis-prod \
                   [--name web-01] [--work D:\ci\_work] \
                   [--environment production --tags iis,web] [--capability key=value]
```

| Flag | Required | Description |
|---|---|---|
| `--url` | Yes | Server URL. Must be `https://` unless `--insecure-dev` is set. |
| `--token` | Yes | Registration token (`rt_...`). Tokens are scoped to pools and environments, expire, have a use limit, and can be revoked. |
| `--pool` | Yes | Pool to join. The token must allow it. If the token has auto-create enabled, a missing pool is created. |
| `--name` | No | Agent name, unique within the pool. Default: TBD (M5). |
| `--work` | No | Work folder. Default: TBD (M5). Examples use `/var/lib/ci-agent` and `D:\ci\_work`. |
| `--environment` | No | Environment to join as a `virtualMachine` resource. The token must allow it. |
| `--tags` | No | Comma-separated tags for the environment resource, for example `iis,web`. Deployment jobs select targets by tags. |
| `--capability` | No | User capability as `key=value`, matched by job `demands`. Whether the flag can repeat is TBD (M5); capabilities can also be edited with `PATCH /api/agents/{id}`. |
| `--insecure-dev` | No | Allow an `http://` server URL. Local development only. |

Behaviour:

- `configure` calls `POST /api/agent/v1/register` and writes `agent.json` and
  `credentials.json` (below).
- Running `configure` again with the same name re-registers. The server rotates the agent secret
  and keeps the agent id when the token allows it.
- Heartbeat interval and poll wait come from the server; there are no agent flags for them.
- On start, the agent downloads missing externals from the server: MinGit on Windows (node24 only once plugin tasks exist, post-v1).

Bootstrap scripts ([deploy/cloud-init.yaml](../deploy/cloud-init.yaml),
[deploy/user-data.ps1](../deploy/user-data.ps1)) use shell variables such as `CI_URL`,
`CI_REG_TOKEN`, `CI_POOL`, `CI_ENVIRONMENT` and `CI_TAGS`. They only feed the `configure` command
line; `ci-agent` does not read them. The cloud-init example deletes its env file after
`configure`. See [agents.md](agents.md).

### Agent file locations

| File or folder | Contents | Protection |
|---|---|---|
| `agent.json` | `url`, `agentId`, `pool` | Readable by the service account. |
| `credentials.json` | Agent secret | Linux: mode `0600`, owner = the service account (`ci-agent`). Windows: ACL for `SYSTEM` and `Administrators` only. |
| `<work>/` | Job workspaces and the task cache | Owned by the service account. |

`agent.json` and `credentials.json` live in `/etc/ci-agent` on Linux and `C:\ProgramData\ci-agent` on Windows.

Work folder layout:

```
<work>/
  _tasks/<name>_<id>/<version>/   cached plugin task bundles
  <pipelineId>/                   Pipeline.Workspace
    s/                            sources (Build.SourcesDirectory); several checkouts go to s/<repoName>
    a/                            staging (Build.ArtifactStagingDirectory); recreated per run
    b/                            binaries (Build.BinariesDirectory)
    TestResults/                  recreated per run
    <artifact>/                   downloaded artifacts
```

- `workspace.clean: outputs | resources | all` on a job controls what is cleaned. See
  [yaml-reference.md](yaml-reference.md).
- A `checkout` `path:` is relative to `Pipeline.Workspace`.
- `SecureFileDownload@1` writes to the agent temp folder and deletes the file at job end.
- Locations of the externals cache, the temp and tools folders, and the log spill folder (used
  when the server is unreachable) are TBD (M5/M8). Their variables are listed in
  [variables.md](variables.md).
- In container jobs the agent mounts `<work>` at `/__w`, externals at `/__a/externals` (read-only)
  and tasks at `/__a/tasks` (read-only).

## TLS

- **Server.** TLS is required. Either set `CI_TLS_CERT` and `CI_TLS_KEY`, or terminate TLS at a
  reverse proxy. The session cookie is `Secure`, so the UI works only over HTTPS.
- **Agent.** Refuses `http://` server URLs unless `--insecure-dev` is set. The agent is a Go
  binary and trusts the operating system's certificate store; install a private CA there. A
  dedicated CA-file flag is TBD (M5).
- **Reverse proxy.** Allow idle or read timeouts longer than the 30 s long-poll (60 s or more), do
  not buffer SSE responses (`/api/dispatches/{id}/logs?stream=1`), and allow large request and
  response bodies on the git proxy path (`/api/agent/v1/git/`).
- **Database.** Set `sslmode` in `CI_DATABASE_URL`.
- **Object storage.** Use an `https://` `CI_S3_ENDPOINT`. Agents connect to it directly with
  presigned URLs, so it must be reachable from agent networks.
- **Webhooks.** Git hosts must reach `CI_PUBLIC_URL` at `/api/hooks/{connectionId}` over HTTPS.
  When they cannot, publish only the webhook path through a DMZ proxy
  ([git-hosts.md](git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)), or set the
  connection's `triggerMode` to `poll` ([git-hosts.md](git-hosts.md#2-trigger-modes)).
- **Git hosts, outbound.** The server needs outbound HTTPS to each git host: git for mirrors and
  polling, and the host API for pull request polling and status reporting
  ([git-hosts.md](git-hosts.md#3-polling), [git-hosts.md](git-hosts.md#5-status-reporting)).

Security background: [security.md](security.md).
