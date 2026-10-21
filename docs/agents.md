# Agents

> Status: design specification (Phase A). Not implemented yet.

`ci-agent` is the pull agent that runs jobs on build machines and deployment targets. This document covers pools, environments, capabilities and demands, auto-registration, installation on Linux and Windows, and the heartbeat and long-poll loops. It also covers the workspace, cancellation, container jobs and troubleshooting.

Related: [architecture.md](architecture.md), [api/agent-protocol.md](api/agent-protocol.md), [environments-and-approvals.md](environments-and-approvals.md), [deployment-strategies.md](deployment-strategies.md), [security.md](security.md), [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md).

## Contents

- [Concepts](#concepts)
- [Auto-registration flow](#auto-registration-flow)
- [Registration tokens](#registration-tokens)
- [ci-agent commands and configure flags](#ci-agent-commands-and-configure-flags)
- [Linux install](#linux-install)
- [Windows install](#windows-install)
- [Credentials storage](#credentials-storage)
- [Heartbeat, long-poll and the watchdog](#heartbeat-long-poll-and-the-watchdog)
- [Workspace layout](#workspace-layout)
- [Running jobs](#running-jobs)
- [Container jobs](#container-jobs)
- [Externals](#externals)
- [Re-registration and secret rotation](#re-registration-and-secret-rotation)
- [Troubleshooting](#troubleshooting)
- [Open items](#open-items)

## Concepts

The agent only makes **outbound HTTPS** calls to the server (ADR 0001, see [adr/](adr/)). Targets need no inbound ports, no SSH keys and no remote-management passwords.

| Concept | What it is | Example |
|---|---|---|
| **Pool** | A named group of agents. A `job` with `pool: <name>` runs on any agent of that pool that meets its demands. Every agent belongs to exactly one pool | `linux-docker-builds`, `windows-iis-prod` |
| **Environment resource** | An extra membership: the agent is also a `virtualMachine` resource of an environment, with tags. Deployment jobs with `resourceType: virtualMachine` select resources by tags and pin one dispatch to each resource's agent | `production` / `web-01` / tags `iis,web` |
| **Capabilities** | Key/value facts about the agent. System capabilities are detected at startup (OS, architecture, tools). User capabilities are set with `--capability key=value` or by an admin | `Agent.OS=Linux`, `docker`, `psql` |
| **Demands** | Requirements a job puts on the agent. The dispatcher hands a job only to an agent whose capabilities satisfy all its demands | `demands: [ docker ]`, `Agent.OS -equals Linux` |

Demands come from three places:

1. The job's `pool.demands` list:

   ```yaml
   pool:
     name: linux-docker-prod
     demands: [ Agent.OS -equals Linux, psql ]   # "psql" = capability must exist
   ```

2. Task manifests (`demands:` in `task.yaml`). See [plugin-sdk.md](plugin-sdk.md).
3. Automatic demands. For example, `BashScript@1` on Windows adds a `bash` demand (Git Bash or WSL). See [tasks/BashScript.md](tasks/BashScript.md).

Admins edit user capabilities and enable or disable an agent with `PATCH /api/agents/{id}`. See [api/rest.md](api/rest.md#agents-and-pools).

## Auto-registration flow

A new VM boots, downloads the agent from the server, registers with a pre-shared registration token, and starts polling. No human logs in to the VM.

```mermaid
sequenceDiagram
    autonumber
    participant VM as New VM (cloud-init / user-data)
    participant A as ci-agent
    participant S as ci-server
    participant D as PostgreSQL
    VM->>S: GET /download/ci-agent-<os>-amd64
    S-->>VM: agent binary
    VM->>A: ci-agent configure --url --token rt_… --pool … [--environment … --tags …]
    A->>S: POST /api/agent/v1/register {token, name, pool, environments, os, arch, version, capabilities}
    S->>D: token hash valid? not revoked, not expired, uses < max_uses?
    S->>D: pool in allowed_pools? (create it if auto_create)
    S->>D: environments in allowed_environments?
    S->>D: INSERT agents (secret_hash, enabled = not held) and environment_resources, uses + 1
    S-->>A: {agentId, secret, heartbeatSeconds: 10, pollWaitSeconds: 30}
    A->>A: write agent.json + credentials.json (restricted ACL)
    VM->>A: ci-agent service install, then start the service
    loop every 10 s
        A->>S: POST /heartbeat {status}
        S-->>A: {cancel: [], drain: false}
    end
    loop while idle
        A->>S: GET /jobs/next?wait=30
        S-->>A: 204 No Content, or a JobMessage
    end
```

The registration token is used once, in `configure`. After that the agent authenticates with its own secret: `Authorization: Bearer <agentSecret>`.

## Registration tokens

A registration token lets machines register without a human. Admins create tokens (`regtokens.manage`). The token value is shown **once**; the server stores only its hash.

| Field | Meaning |
|---|---|
| `name` | Label, for example `iis-prod-fleet-2026-10` |
| `allowed_pools` | Pools an agent may join with this token |
| `allowed_environments` | Environments an agent may join as a resource |
| `auto_create` | Create a listed pool if it does not exist yet (the pool is marked `auto_created`) |
| `expires_at` | After this time the token is refused |
| `max_uses` | Number of registrations allowed; `uses` counts them |
| `revoked` | A revoked token is refused at once |
| `start_disabled` | Per-token flag ("hold until enabled"): agents registered with it start `enabled=false` until an admin enables them |

Create a token:

```bash
curl -sS https://ci.example.internal/api/regtokens \
  -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
  -H "Content-Type: application/json" \
  -d '{
        "name": "iis-prod-fleet-2026-10",
        "allowedPools": ["windows-iis-prod"],
        "allowedEnvironments": ["production"],
        "autoCreate": false,
        "expiresAt": "2026-10-27T00:00:00Z",
        "maxUses": 20
      }'
```

```json
{
  "id": 4,
  "name": "iis-prod-fleet-2026-10",
  "token": "rt_Q2h1bmt5LXJhbmRvbS12YWx1ZQ",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["production"],
  "autoCreate": false,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20,
  "uses": 0
}
```

Good practice:

- One token per fleet and rollout, with a short expiry and a `max_uses` close to the number of machines.
- Scope it to the pools and environments that fleet needs, and nothing else.
- Use "hold until enabled" for production pools, so that a new agent cannot take work until an admin has looked at it.
- Revoke the token when the rollout ends.

## ci-agent commands and configure flags

```
ci-agent configure --url https://ci.example.internal --token rt_xxx --pool windows-iis-prod \
                   [--name web-01] [--work D:\ci\_work] \
                   [--environment production --tags iis,web] [--capability key=value]
ci-agent service install      # Windows: SCM service "ci-agent"; Linux: systemd unit
ci-agent service uninstall
ci-agent run                  # foreground (containers, debugging)
ci-agent version
```

`configure` flags:

| Flag | Required | Meaning |
|---|---|---|
| `--url` | yes | Server URL. Must be `https://` |
| `--token` | yes | Registration token (`rt_…`) |
| `--pool` | yes | Pool to join. Must be in the token's `allowed_pools` |
| `--name` | no | Agent name, unique per pool. Also the resource name in environments |
| `--work` | no | Work folder, for example `/var/lib/ci-agent` or `D:\ci\_work` |
| `--environment` | no | Environment to join as a `virtualMachine` resource |
| `--tags` | no | Comma-separated tags for that resource, for example `iis,web` |
| `--capability` | no | `key=value` user capability. Repeatable |
| `--insecure-dev` | no | Allow an `http://` URL. Development only |

`configure` calls `POST /register` and writes `agent.json` and `credentials.json`.

## Linux install

### cloud-init

[deploy/cloud-init.yaml](../deploy/cloud-init.yaml):

```yaml
#cloud-config
write_files:
  - path: /etc/ci-agent/env
    permissions: '0600'
    content: |
      CI_URL=https://ci.example.internal
      CI_REG_TOKEN=rt_REPLACE_ME
      CI_POOL=linux-docker-prod
      CI_ENVIRONMENT=production
      CI_TAGS=docker,orders
runcmd:
  - curl -fsSL https://ci.example.internal/download/ci-agent-linux-amd64 -o /usr/local/bin/ci-agent
  - chmod 0755 /usr/local/bin/ci-agent
  - set -a; . /etc/ci-agent/env; set +a
  - ci-agent configure --url "$CI_URL" --token "$CI_REG_TOKEN" --pool "$CI_POOL" --environment "$CI_ENVIRONMENT" --tags "$CI_TAGS" --work /var/lib/ci-agent
  - ci-agent service install
  - shred -u /etc/ci-agent/env
  - systemctl enable --now ci-agent
```

What it does:

1. Writes the settings, including the registration token, to a root-only file (`0600`).
2. Downloads the agent binary from the server.
3. Registers: pool `linux-docker-prod`, environment `production` with tags `docker,orders`.
4. Installs the systemd unit, then shreds the settings file so the token does not stay on disk.
5. Enables and starts the service.

### systemd

`ci-agent service install` writes `/etc/systemd/system/ci-agent.service`. The repository also ships the unit as [deploy/ci-agent.service](../deploy/ci-agent.service) for image builders.

```bash
sudo systemctl status ci-agent
sudo journalctl -u ci-agent -f
sudo systemctl restart ci-agent
```

Manual install on an existing host follows the same steps: download the binary, run `ci-agent configure`, then `ci-agent service install` and `systemctl enable --now ci-agent`. `deploy/install-agent.sh` wraps them.

Linux prerequisites:

- outbound HTTPS to the server and to the object-storage endpoint
- `git` on `PATH`, for checkout
- `bash`
- Docker, only for container jobs

## Windows install

### user-data

[deploy/user-data.ps1](../deploy/user-data.ps1):

```powershell
<powershell>
$ErrorActionPreference = 'Stop'
$url = 'https://ci.example.internal'
New-Item -ItemType Directory -Force C:\ci-agent | Out-Null
Invoke-WebRequest "$url/download/ci-agent-windows-amd64.exe" -OutFile C:\ci-agent\ci-agent.exe
& C:\ci-agent\ci-agent.exe configure --url $url --token 'rt_REPLACE_ME' `
    --pool windows-iis-prod --environment production --tags iis,web --work D:\ci\_work
& C:\ci-agent\ci-agent.exe service install
Start-Service ci-agent
</powershell>
```

The token stays readable in the instance's user-data for the life of the VM. Give Windows fleet tokens a short expiry and a tight `max_uses`, and revoke them after the rollout.

### Windows service

`ci-agent service install` registers an SCM service named `ci-agent`, with automatic (delayed) start.

```powershell
Get-Service ci-agent
Restart-Service ci-agent
& C:\ci-agent\ci-agent.exe version
```

`deploy/install-agent.ps1` wraps the manual install. On Windows the agent downloads MinGit from the server at startup, so the host does not need git installed. Install Git Bash or WSL and add the `bash` capability if pipelines use `BashScript@1` there.

## Credentials storage

`configure` writes two files:

| File | Contents | Protection |
|---|---|---|
| `agent.json` | Server URL, agent id, pool | Normal file permissions |
| `credentials.json` | Agent secret | Linux: mode `0600`, owner = the service account (`ci-agent`). Windows: ACL with SYSTEM and Administrators only |

Example contents (field names illustrative):

```json
{"url": "https://ci.example.internal", "agentId": 57, "pool": "windows-iis-prod"}
```

```json
{"secret": "…"}
```

The server stores only a hash of the secret. The secret is never used for git or object storage. Git goes through the job-token proxy, and artifacts use presigned URLs. See [security.md](security.md#token-types-and-lifetimes).

## Heartbeat, long-poll and the watchdog

The agent runs two loops.

**Heartbeat** (every 10 s): `POST /api/agent/v1/heartbeat` sends the status and the current dispatch. The response carries a `cancel` list and a `drain` flag. After 3 failures in a row the agent logs a warning and keeps trying. The running job keeps running; the server decides whether the agent is lost.

**Poll**: `GET /api/agent/v1/jobs/next?wait=30` is a long-poll. The server answers `204` after 30 s with no work, or returns a JobMessage as soon as a dispatch is claimed. On errors the agent backs off from 1 s up to 60 s, with jitter. The agent polls only when it is idle: **one job at a time**.

**Watchdog** (server leader, every 15 s):

- An agent with `last_heartbeat_at` older than 45 s (`CI_HEARTBEAT_TIMEOUT`) is marked `offline`.
- Its running dispatches get `result=Failed` with the issue `AgentLost`. In a rolling deployment this triggers the halt rule. See [deployment-strategies.md](deployment-strategies.md#7-agent-lost-during-a-deployment).
- Queued dispatches pinned to that agent fail after 5 minutes.
- When a dispatch passes `timeout_at`, the cancel flag goes out in the next heartbeat. After `cancelTimeoutInMinutes` the dispatch is force-failed.
- Job tokens of finished dispatches are revoked.

Known gap: after a server or database outage longer than 45 s, every heartbeat is stale at once, so the first watchdog pass could mark the whole fleet offline. A start-up grace period is tracked as TD-01 in [tech-debt.md](tech-debt.md).

| Timer | Value | Side |
|---|---|---|
| Heartbeat interval | 10 s (`heartbeatSeconds`) | agent |
| Long-poll wait | 30 s (`pollWaitSeconds`) | agent |
| Poll back-off on errors | 1 s up to 60 s, jitter | agent |
| Offline threshold | 45 s (`CI_HEARTBEAT_TIMEOUT`) | server |
| Watchdog tick | 15 s | server |
| Queued dispatch pinned to an offline agent | fails after 5 min | server |
| Log batch | every 1 s or 200 lines | agent |
| Job timeout | `timeoutInMinutes` (default 60; 0 = max 360) | server |
| Cancel grace | `cancelTimeoutInMinutes` (default 5) | server |
| Process kill (Linux) | SIGTERM, then SIGKILL after 5 s | agent |

## Workspace layout

```
<work>/                                   --work, e.g. /var/lib/ci-agent or D:\ci\_work
├── _tasks/<name>_<id>/<version>/          cached task bundles
└── <pipelineId>/                          $(Pipeline.Workspace)
    ├── s/                                 $(Build.SourcesDirectory): one checkout
    │   └── <repoName>/                    several checkouts: s/<repoName>
    ├── a/                                 $(Build.ArtifactStagingDirectory), recreated per run
    ├── b/                                 $(Build.BinariesDirectory)
    ├── TestResults/                       recreated per run
    ├── drop/                              downloaded artifact: $(Pipeline.Workspace)/<artifact>
    └── templates/                         checkout with path: templates
```

- `checkout` with `path:` is relative to `$(Pipeline.Workspace)`.
- `workspace.clean` (`outputs` | `resources` | `all`) is honoured. See [yaml-reference.md](yaml-reference.md).
- Secure files from `SecureFileDownload@1` go to the agent temp folder and are deleted at job end.
- Variables for these paths: [variables.md](variables.md).

## Running jobs

- **One job at a time.** An agent claims one dispatch, runs it, completes it, and only then polls again. A deployment target that is busy delays its batch.
- **Steps.** For each step the agent evaluates `enabled` and `condition`, expands `$(var)` macros, builds the environment, and runs the task. It applies `timeoutInMinutes`, `retryCountOnTaskFailure` and `continueOnError`.
- **Logs.** Output goes through the `##ci` parser, then the secret masker, then a batch upload every 1 s or 200 lines. If the server is unreachable, the backlog spills to disk and uploads later. See [logging-commands.md](logging-commands.md).
- **Cancel.** A run cancel or a job timeout arrives in the heartbeat response's `cancel` list. The agent stops the process tree:
  - Linux: the step runs in its own process group (`setpgid`). The agent sends SIGTERM, then SIGKILL after 5 s.
  - Windows: the child runs in a Job Object with kill-on-close.
  - If the agent has not reported within `cancelTimeoutInMinutes`, the server force-fails the dispatch.
- **Graceful stop.** Stopping the service finishes the current step, reports it, then exits. A second stop signal kills the process tree at once.
- **Drain.** When a heartbeat response has `drain: true`, the agent finishes its current job and stops claiming new ones.

## Container jobs

Container jobs (`container:`, `services:`, step `target:`) run on **Linux agents with Docker** in v1. On Windows agents they are a compile error until a later milestone (open item O6).

Requirements:

- Docker CLI on the agent, and permission for the agent's account to use the Docker daemon.
- Images reachable from the agent. Registry login uses a `registry` service connection (`docker login --password-stdin`).
- The job image must provide `tail`, because the job container is kept alive with `tail -f /dev/null`.

What the agent does:

1. `docker network create ci_<dispatch>`.
2. For each service: `docker run -d --network … --network-alias <name> <image> <options>`.
3. Job container: `docker create --network … -v <work>:/__w -v <externals>:/__a/externals:ro -v <tasks>:/__a/tasks:ro --entrypoint tail <image> -f /dev/null`, then start it.
4. Steps run with `docker exec -w <wd> -e … <ctr> <cmd>`. `target: host` runs a step on the agent itself.
5. Cleanup always runs at the end: containers, then the network.

`mapDockerSocket` gives the container control of the host's Docker daemon, which equals root on the host. Avoid it on shared agents. See [security.md](security.md).

## Externals

At startup the agent downloads any missing externals from the server:

| Name | Used for |
|---|---|
| `node24-linux-x64.tar.gz` | `node` plugin handler on Linux (post-v1) |
| `node24-win-x64.zip` | `node` plugin handler on Windows (post-v1) |
| `mingit-x64.zip` | git on Windows |

Endpoint: `GET /api/agent/v1/externals/{name}`. The server serves them from `CI_EXTERNALS_DIR`, filled by `tools/fetch-externals.sh`. Agents therefore need no internet access. See [configuration.md](configuration.md).

## Re-registration and secret rotation

Running `configure` again with the **same name** re-registers the agent. The server rotates the secret and keeps the agent id, when the registration token allows it. The agent's pool and environment memberships stay attached to the same agent id.

```bash
sudo systemctl stop ci-agent
sudo ci-agent configure --url https://ci.example.internal --token rt_NEW \
  --pool linux-docker-prod --name orders-03 \
  --environment production --tags docker,orders --work /var/lib/ci-agent
sudo systemctl start ci-agent
```

The old secret stops working at once. Full procedure: [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md).

If a secret may have leaked, first disable the agent (`PATCH /api/agents/{id}` with `{"enabled": false}`), then rotate it, or delete the agent and register a new one.

## Troubleshooting

| Symptom | Likely cause | Fix |
|---|---|---|
| `configure` fails with `401 unauthorized` | Token mistyped, expired, revoked, or `max_uses` reached | Create a new token. Check `expires_at` and `uses` |
| `configure` fails with `403 forbidden` | Pool or environment not in the token's scope | Use a token scoped to that pool and environment |
| `configure` refuses the URL | `http://` URL; TLS is required | Use `https://`. `--insecure-dev` is for development only |
| Agent registered, never runs jobs | Token holds new agents until enabled | Enable the agent in **Pools & agents** or `PATCH /api/agents/{id}` |
| Agent online, jobs stay queued | Demands not met, wrong pool, or agent busy | Compare job demands with the agent's capabilities; add `--capability` or install the tool |
| Agent shows `offline` | Service stopped, host down, or no outbound HTTPS | `systemctl status ci-agent` / `Get-Service ci-agent`; check the firewall and proxy to the server URL |
| Deployment fails with `target offline: web-04` | An enabled target agent is not online | Bring it online, or take it out of the target set. See [deployment-strategies.md](deployment-strategies.md#2-target-selection) |
| Dispatch failed with `AgentLost` | No heartbeat for 45 s during a job | [runbooks/agent-lost-during-deployment.md](runbooks/agent-lost-during-deployment.md) |
| Artifact upload or download hangs | Agent cannot reach the object-storage endpoint | Allow outbound HTTPS to the `CI_S3_ENDPOINT` host |
| Artifact download fails sha256 verification | Object changed or damaged in storage | Do not bypass. Investigate the bucket (versioning, object lock) |
| Checkout fails with `401` / `403` from the git proxy | Job token expired, or the SHA is not pinned in the run | Check the job timeout. Only SHAs pinned at compile time can be fetched |
| `BashScript@1` never runs on a Windows agent | Missing `bash` capability | Install Git Bash or WSL, then add `--capability bash=<path>` |
| Container job fails on a Windows agent | Not supported in v1 | Use a Linux agent with Docker |
| Task bundle download returns `404` | Plugin not imported, or version missing | `ci-server task import <dir-or-zip>`. See [plugin-sdk.md](plugin-sdk.md) |
| Agent requests return `401` after a while | Secret rotated by a second `configure`, or agent deleted | Re-run `configure` on this host with a valid token |

## Open items

- **TBD:** name of the "hold until enabled" flag on registration tokens. The threat model requires it; the data model does not have the column yet.
- **TBD:** what "when the token allows it" means for re-registration (same pool and environments in scope, or an explicit flag).
- **TBD:** default `--name` (proposed: the hostname) and default `--work` folder.
- Config directory: `/etc/ci-agent` on Linux, `C:\ProgramData\ci-agent` on Windows (holds `agent.json` and `credentials.json`). **TBD:** the agent's own log file.
- Service account: `ci-agent` (system user, in group `docker` when Docker is used) on Linux; `LocalSystem` on Windows, which IIS management needs.
- **TBD:** how an admin triggers `drain` (for example on disable).
- **TBD:** whether `allowed_pools` / `allowed_environments` empty means "none" or "any", and whether a null `max_uses` means unlimited.
- **TBD:** the list of system capabilities detected at startup, the demand operators beyond `-equals`, and precedence between user and system capabilities with the same key.
- **TBD:** checksum verification of downloaded externals and agent binaries.
- **TBD:** locations of the externals and temp folders in the workspace.
- Tracked in [tech-debt.md](tech-debt.md): TD-01 (watchdog grace period), TD-05 (Node runtime must track a supported LTS line), TD-16 (no agent self-update), TD-19 (one job per agent).
