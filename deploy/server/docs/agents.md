# Agents

> Status: pools, registration tokens, registration, the heartbeat, the job poll, the watchdog, capability detection and service install are implemented in milestone M5. Running jobs and the workspace are implemented in M8. Robots are implemented in M14b and merged back into registration tokens in M1 (ADR 0056). Container jobs are implemented after v1 (2026-10-29), in ADR 0030. Externals are not in v1 (post-v1).

`minzo-client` is the pull agent that runs jobs on build machines and deployment targets. This document covers pools, environments, capabilities and demands, auto-registration, installation on Linux, Windows and macOS, and the heartbeat and long-poll loops. It also covers the workspace, cancellation, container jobs and troubleshooting.

Related: [architecture.md](architecture.md), [api/agent-protocol.md](api/agent-protocol.md), [environments-and-approvals.md](environments-and-approvals.md), [deployment-strategies.md](deployment-strategies.md), [security.md](security.md), [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md), ADR 0013.

## Contents

- [Concepts](#concepts)
- [Auto-registration flow](#auto-registration-flow)
- [Registration tokens](#registration-tokens)
- [minzo-client commands and configure flags](#minzo-client-commands-and-configure-flags)
- [Linux install](#linux-install)
- [Windows install](#windows-install)
- [macOS install](#macos-install)
- [Self-contained install (several agents on one host)](#self-contained-install-several-agents-on-one-host)
- [Credentials storage](#credentials-storage)
- [Building and publishing agent binaries](#building-and-publishing-agent-binaries)
- [Updating agents from the dashboard](#updating-agents-from-the-dashboard)
- [Heartbeat, long-poll and the watchdog](#heartbeat-long-poll-and-the-watchdog)
- [Workspace layout](#workspace-layout)
- [Running jobs](#running-jobs)
- [Restarting the machine](#restarting-the-machine)
- [Container jobs](#container-jobs)
- [Externals](#externals)
- [Re-registration and secret rotation](#re-registration-and-secret-rotation)
- [Troubleshooting](#troubleshooting)
- [Open items](#open-items)

## Concepts

The agent only makes **outbound HTTPS** calls to the server (ADR 0001). Targets need no inbound ports, no SSH keys and no remote-management passwords.

| Concept | What it is | Example |
|---|---|---|
| **Pool** | A named group of agents. A `job` with `pool: <name>` runs on any agent of that pool that meets its demands. Every agent belongs to exactly one pool. Pool names are global, keep the case they were created with, and are unique and matched without regard to case: an agent that registers into `Linux` joins the pool stored as `linux` | `linux-docker-builds`, `windows-iis-prod` |
| **Environment resource** | An extra membership: the agent is also a `virtualMachine` resource of an environment, with tags. The resource is named after the agent. Deployment jobs with `resourceType: virtualMachine` select resources by tags and pin one dispatch to each resource's agent. An admin can instead add a whole pool to an environment on its Resources tab; `resourceType: pool` then deploys to every agent of the pool, or the tagged ones, with no `--environment` on any agent ([environments-and-approvals.md](environments-and-approvals.md#pool-resources)) | `platform/production` / `web-01` / tags `iis,web` |
| **Capabilities** | Key/value facts about the agent. System capabilities are detected at start: the agent's name, OS, architecture, version, host name and IP address, and the path of each known tool on `PATH`. `--capability key=value` values are reported with them. An admin sets user capabilities with `PATCH /api/agents/{id}` | `Agent.OS=Linux`, `docker=/usr/bin/docker` |
| **Demands** | Requirements a job puts on the agent. The dispatcher hands a job only to an agent whose capabilities satisfy all its demands | `demands: [ docker ]`, `Agent.OS -equals Linux` |

**Deleting a pool** (since 2026-10-30, permission `pools.delete`, Admin only by default): a pool that no agent, live registration token, or queued or running job uses is deleted at once. A pool that is a resource of an environment cannot be deleted, even by force, until it is removed from those environments; the refusal names them. A pool in use is refused with what uses it; a force delete, which asks for the pool's name, deletes its agents as `DELETE /api/agents/{id}` does (their credentials stop working, and their environment resources leave their environments). Any delete takes the pool out of every token and deletes a token left with no pool, or revokes it while an agent of another pool still names it as its registrar. Deleting agents or tokens this way also needs `agents.delete` or `regtokens.revoke` at All. Queued or running jobs for the pool block even a force delete: cancel them or let them finish. Finished jobs keep their history. A pipeline whose YAML names a deleted pool is not changed; its job fails when a later run schedules it, with `pool '<name>' does not exist`. See [api/rest.md](api/rest.md#delete-apipoolsid).

**Pool settings** (since migrations 0080 and 0081, permission `pools.create`, the pool's row menu → **Settings** on **Pools and agents**): **Projects that can use it** is All projects (the default) or a list. A job of any other project fails when it starts, and one already queued fails with `PoolNotAllowed`. **Allow normal jobs on agents that belong to an environment** is off by default, so such an agent takes only the jobs of stages that deploy to its environment ([environments-and-approvals.md](environments-and-approvals.md#normal-jobs-on-the-agents-of-an-environment)). The API is [`PATCH /api/pools/{id}`](api/rest.md#patch-apipoolsid).

System capabilities, detected each time the agent starts:

| Capability | Value |
|---|---|
| `Agent.Name` | The agent name |
| `Agent.OS` | `Linux`, `Windows` or `Darwin` (macOS) |
| `Agent.OSArchitecture` | `X64` or `ARM64` |
| `Agent.Version` | The agent version |
| `Agent.ComputerName` | The host name |
| `Agent.IPAddress` | The machine's own IPv4 address: the one it uses on its default route, else its first one. Left out when it has none. It is read when the agent starts, so restart the agent after the address changes. In a cloud this is the private address |
| `Agent.Tags` | The tags given to `configure --tags`, for example `iis,web`. Left out when there are none. An agent configured by a version older than 1.0.10 shows it once `configure` runs on it again |
| `containerJobs` | `true` on Linux when the `docker` CLI is on `PATH` ([Container jobs](#container-jobs)) |
| `singleFileArtifacts` | `true`: the agent can upload and download a one-file artifact as that file, without an archive (ADR 0043) |
| `git`, `sh`, `pwsh`, `powershell`, `python3`, `python`, `docker`, `node`, `npm`, `java`, `dotnet`, `go`, `make`, `curl`, `tar`, `zip`, `unzip`, `psql`, `cmd`, `cmake`, `ant`, `pod` | The tool's path, for each one found on `PATH`. No version is detected |
| `bash` | The bash the script tasks run. On Linux, `bash` on `PATH`. On Windows, the `bash.exe` of Git for Windows (its `InstallPath` in `HKLM\SOFTWARE\GitForWindows`, then `%ProgramFiles%\Git\bin`), else the first `bash.exe` on `PATH` outside `System32` and `WindowsApps`, which start WSL. WSL bash is not detected |
| `maven` | The path of `mvn` on `PATH`, for `MavenBuild@1` |
| `node.js` | The path of `node` on `PATH`, for `GruntRun@1` and `GulpRun@1` |
| `msbuild` | The MSBuild that `MsBuildRun@1` picks for `latest` and `x86`. On Windows, from the newest Visual Studio or Build Tools install that `vswhere.exe` reports, else `%ProgramFiles(x86)%\MSBuild\14.0` or `12.0`, else the .NET Framework 4.0 folder. On Linux, `msbuild` on `PATH` |
| `visualstudio` | Windows only: the folder of the newest Visual Studio or Build Tools install with MSBuild, from `vswhere.exe` under `%ProgramFiles(x86)%\Microsoft Visual Studio\Installer`, for `SolutionBuild@1` |
| `sqlpackage` | `sqlpackage` on `PATH`, else the `SqlPackage.exe` of the newest `%ProgramFiles%\Microsoft SQL Server\<nnn>\DAC\bin` folder, for `SqlDacpacDeploy@1` |
| `xcode` | macOS only: the Developer folder of the selected Xcode, as `xcode-select -p` prints it, when that folder holds `xcodebuild`, so not with only the Command Line Tools. The Apple tasks demand it |

Precedence: a `--capability` value replaces a detected capability with the same name, ignoring case. A user capability set by an admin replaces a reported one with the same name, also ignoring case.

Demands come from three places:

1. The job's `pool.demands` list:

   ```yaml
   pool:
     name: linux-docker-prod
     demands: [ Agent.OS -equals Linux, psql ]   # "psql" = capability must exist
   ```

2. Task manifests (`demands:` in `task.yaml`). See [plugin-sdk.md](plugin-sdk.md).
3. Automatic demands from the task manifests: `bash` for `BashScript@1` (Git for Windows on Windows), `docker` for `Docker@1` and `ComposeServices@1`, and `Agent.OS -equals Windows` for the IIS tasks. Since M12 the server adds them to every dispatch that any agent of the pool may claim; a dispatch pinned to one deployment target or hook agent gets none. A demand that depends on an input value, such as `pwsh`, is not added (TD-74), so list it in `pool.demands` on a mixed pool. See [tasks/README.md](tasks/README.md#calling-a-task).

A demand is `name` (the capability exists) or `name -equals value` (it exists and equals the value). Names, the operator and values ignore case; the value is the rest of the text, trimmed. A demand that does not parse never matches, and the server logs it once per dispatch.

Admins edit user capabilities and enable or disable an agent with `PATCH /api/agents/{id}`. See [api/rest.md](api/rest.md#agents-and-pools).

## Auto-registration flow

A new VM boots, downloads the agent from the server, registers with a pre-shared registration token, and starts polling. No human logs in to the VM.

```mermaid
sequenceDiagram
    autonumber
    participant VM as New VM (cloud-init / user-data)
    participant A as minzo-client
    participant S as minzo-server
    participant D as PostgreSQL
    VM->>S: GET /download/minzo-client (or minzo-client.exe), no sign-in
    S-->>VM: agent binary
    VM->>A: minzo-client configure --url --token mz_… --pool … [--environment … --tags …]
    A->>S: POST /api/agent/v1/register {token, name, pool, environments, tags, os, arch, version, capabilities, publicKey}
    S->>D: lock the token row: known, not revoked, not expired, uses < maxUses?
    S->>D: pool in allowedPools? (create it if autoCreate)
    S->>D: each environment resolved among allowedEnvironments, and exists?
    S->>D: insert or take over the agent (public key, enabled unless held), replace its resources, uses + 1, audit
    S-->>A: {agentId, poolId, heartbeatSeconds: 10, pollWaitSeconds: 30, brand}
    A->>A: write agent.json + agent.key + env.json + .env
    VM->>A: minzo-client service install, then start the service
    A->>S: POST /token, signed with agent.key (again before each hour ends)
    S-->>A: access token mza_…, valid for 1 h
    loop every 10 s
        A->>S: POST /heartbeat {status, capabilities until accepted}
        S-->>A: {cancel: [], drain: false}
    end
    loop while idle, after the first accepted heartbeat
        A->>S: GET /jobs/next?wait=30
        S-->>A: 204 No Content, or a job message
    end
```

The registration token is used once, in `configure`. After that the agent signs in with its own key: it exchanges a signed request for a one-hour access token, and sends that as `Authorization: Bearer mza_…` ([Credentials storage](#credentials-storage)). A new agent is offline until its first heartbeat, and gets no work until then.

The server serves the agent files without sign-in, so a machine can fetch the agent before it holds any credential:

| URL | File |
|---|---|
| `GET /download/minzo-client` | Linux x64 agent |
| `GET /download/minzo-client.exe` | Windows x64 agent |
| `GET /download/minzo-client-linux-amd64.tar.gz` | Linux package: the binary, `minzo.service` and `install-agent.sh` |
| `GET /download/install-agent.sh`, `GET /download/install-agent.ps1` | The install scripts (Linux, Windows) |

A browser saves the two binaries under these names too, the command the agent's help and this page write. The server also answers the older addresses `minzo-client-linux-amd64` and `minzo-client-windows-amd64.exe` with the same files: installed agents accept an update only from a name that starts with `minzo-client-`, and copies of older install scripts ask for them. The package and the scripts keep their names, and `curl -o` and `Invoke-WebRequest -OutFile` save under the name you give.

Each unversioned name resolves to the default version set on **Agent binaries > Versions** (Set as default), or to the newest version imported there when none is set or the default has no file of that name, streamed out of the bucket (ADR 0058). The server image carries no agent binaries: until a version is imported, the binary and package URLs answer `404`, so import one before you install the first agent. The image does carry the two install scripts in `/usr/share/minzo/agents` (`MZ_AGENT_DIR`), when its `agents/` folder held them at build time ([The server's agents/ folder](#the-servers-agents-folder)), as the fallback while no script version is imported; `Range` requests work for those, not for an imported file. Any other name is `404`. Signed-in users with `binaries.view` find these files, with their version, size and SHA-256 and the install commands, on **Agent binaries** in the sidebar (ADR 0041). [Building and publishing agent binaries](#building-and-publishing-agent-binaries) says how they are built and imported.

## Registration tokens

A registration token lets machines register without a human. Listing, creating, editing, revoking, extending and rotating tokens needs `regtokens.view`, `regtokens.create` (which also covers the edit), `regtokens.revoke`, `regtokens.renew` and `regtokens.rotate`, which only Admin holds by default ([rbac.md](rbac.md)). API tokens are accepted on list, create, extend and revoke, so rollouts can be scripted; the edit and the rotate need a signed-in session. A caller who holds these permissions at Own scope sees and acts on only the tokens they created. The value is `mz_` followed by 43 characters. It is shown **once**; the server stores only its SHA-256.

For an autoscaling group that boots machines for as long as it runs, create a token with [**Only its own agents**](#tokens-for-an-autoscaler) and extend or rotate it before it expires.

| Field | Meaning |
|---|---|
| `name` | Label, 1 to 100 characters, for example `iis-prod-fleet-2026-10` |
| `allowedPools` | Pools an agent may join with this token. At least one. Each must exist, unless `autoCreate` is set |
| `allowedEnvironments` | Environments an agent may join as a resource, each written `project/environment`. Each must exist. Empty: agents join no environment with this token |
| `autoCreate` | Create a listed pool if it does not exist yet. The pool is marked `autoCreated` and a `pool.create` row is written. Fixed at creation: the edit cannot change it |
| `startDisabled` | "Hold until enabled": every agent registered or re-registered with this token is disabled until an admin enables it |
| `expiresAt` | Required. In the future and at most 365 days away. After it the token is refused. It moves only through an extension or a rotation, never through the edit |
| `ownAgentsOnly` | "Only its own agents": the token re-registers an agent name only when it registered that name itself ([Tokens for an autoscaler](#tokens-for-an-autoscaler)) |
| `maxUses` | Number of registrations allowed; left out means no limit. `uses` counts them. Re-registrations count too |
| `revokedAt` | Set by a revoke. A revoked token is refused at once |

Create a token:

```bash
curl -sS https://ci.example.internal/api/regtokens \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
  -H "Content-Type: application/json" \
  -d '{
        "name": "iis-prod-fleet-2026-10",
        "allowedPools": ["windows-iis-prod"],
        "allowedEnvironments": ["platform/production"],
        "autoCreate": false,
        "startDisabled": true,
        "expiresAt": "2026-10-27T00:00:00Z",
        "maxUses": 20
      }'
```

```json
{
  "id": 4,
  "name": "iis-prod-fleet-2026-10",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "autoCreate": false,
  "startDisabled": true,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20,
  "uses": 0,
  "revokedAt": null,
  "createdAt": "2026-10-20T08:40:02Z",
  "token": "mz_70f5zTjgd-TqlY4H8FU_5Pqg4ra37l5bKG6R5XsXPKg"
}
```

List tokens (never with their values) and revoke one:

```bash
curl -sS https://ci.example.internal/api/regtokens \
  -H "Authorization: Bearer $MZ_API_TOKEN"
curl -sS -X POST https://ci.example.internal/api/regtokens/4/revoke \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
```

Creating a token that names a pool or environment that does not exist answers `400`, naming it, so a typo cannot make a token for nothing.

A revoked, expired or used-up token is refused from that moment. Agents it already registered keep working.

A token that is not revoked can be changed in three ways, none of which touches the agents it already registered:

| Change | Route and permission | Effect |
|---|---|---|
| **Edit token** | `PUT /api/regtokens/{id}`, `regtokens.create`, signed-in session only | Replaces `name`, `allowedPools`, `allowedEnvironments`, `startDisabled`, `ownAgentsOnly` and `maxUses`. The value and the expiry stay; the body may not carry `expiresAt` or `autoCreate`. Only registrations from now on follow the new lists |
| **Extend expiry** | `POST /api/regtokens/{id}/renew`, `regtokens.renew` | Sets the expiry to now plus 1 to 365 days and changes nothing else, so the same value registers agents again with the same pools and environments, and the use count stays (a used-up token is extended in date only). The new expiry must be later than the current one. Works on an expired token too |
| **Rotate value** | `POST /api/regtokens/{id}/rotate`, `regtokens.rotate`, signed-in session only | Issues a new value and a fresh 365-day expiry. The old value is refused at once; there is no overlap window. Agents it registered keep their own keys and keep running jobs, so only machines that register afterwards need the new value |

A revoked token cannot be edited, extended or rotated (`409`); create a new token instead. Deleting a pool also takes it out of every token's pools ([Deleting a pool](#concepts)).

Good practice:

- One token per fleet and rollout, with a short expiry and a `maxUses` close to the number of machines, plus a few for retries.
- Scope it to the pools and environments that fleet needs, and nothing else.
- Use `startDisabled` for production pools, so that a new agent cannot take work until an admin has looked at it.
- Revoke the token when the rollout ends. Whoever holds a token for a pool can re-register an existing agent name in it ([Re-registration](#re-registration-and-secret-rotation)).

### Tokens for an autoscaler

An autoscaling group boots machines for as long as it runs, and each new VM runs `minzo-client configure` with the same value, supplied through `MINZO_TOKEN` or `--token-file` so it stays out of `/proc/<pid>/cmdline`. Such a token wants two things that an ordinary rollout token does not:

- **Only its own agents** (`ownAgentsOnly`). The token re-registers an existing agent name only when that agent was last registered by the same token. Any other re-registration is refused with the same `401` as an unknown token, so the answer does not reveal which names exist, and the server logs a warning `agent registration refused` with the name, the pool and the client address. Without it, whoever holds a long-lived token for a pool can take over any agent name in it. A hostname recycled by the cloud provider hits this rule when the old agent was registered by another token: delete that agent, or configure each VM with a unique `--name`. The rule is judged inside the registration's upsert, on the locked agent row, so two concurrent registrations of one name cannot slip past it.
- **A plan for the expiry.** Every token expires within 365 days; there is no never-expiring token. Before that date, **Extend expiry** moves it without changing the value, so no secret store is touched, or **Rotate value** issues a new value with a fresh 365 days. The Tokens screen flags a token as **Expiring soon** for its last 14 days.

> **Warning.** Anyone holding the value can register agents into the token's pools until it expires, is revoked or is rotated. Keep it in the autoscaler's secret store, never in a VM image, and rotate it after any suspected exposure.

Before ADR 0056 this was a separate kind, the robot, with its own screen, its own four permissions and no expiry at all. Migration 0035 turned every robot into a token with **Only its own agents** on and an expiry 365 days after the upgrade; see [configuration.md](configuration.md#upgrading-across-the-token-merge).

The agents one token registered are listed by `GET /api/agents?registeredBy={id}`, which matches the token that last registered each agent.

`regtoken.create`, `regtoken.edit`, `regtoken.rotate`, `regtoken.revoke` and `regtoken.renew` are audited with the token's id as target and its name in the data. A registration writes `agent.register` or `agent.reregister` with `registrationTokenId` and `registrationTokenName`; rows written before the merge carry `robotId` and `robotName` instead and are never rewritten, because the audit log is a hash chain.

## minzo-client commands and configure flags

```
minzo-client configure --url URL --pool POOL (--token TOKEN | --token-file FILE | MINZO_TOKEN env)
                    [--name NAME] [--work DIR]
                    [--tags a,b] [--environment ENV] [--capability key=value ...]
                    [--env NAME ... | --no-env] [--insecure-dev]
minzo-client run                  # foreground: heartbeat and job poll until stopped
minzo-client service install      # Windows: SCM service "minzo"; Linux: systemd unit; macOS: LaunchAgent
minzo-client service uninstall
minzo-client service status       # print the service's state (systemctl status / sc query / launchctl print)
minzo-client service start | stop | restart   # drive the installed service
minzo-client service name         # print the service name (the install scripts use it)
minzo-client version
```

**Branded names.** The agent takes its product name from its own file name: installed as
`<product>-client` (`<product>-client.exe` on Windows), it uses `<product>` wherever this page says
`minzo` — the default config folder (`/etc/<product>`, `%ProgramData%\<product>`, `~/<product>`), the
service (`<product>`, or `<product>.<pool>.<name>` self-contained), the Linux service account, the
Event Log source and its own messages. A file name without that shape, `minzo-client` included, is
`minzo`. The install scripts and the cloud bootstraps below read the product name from
[`GET /api/org/identity`](api/rest.md#get-apiorgidentity) (`product`, made from the active branding's
application name; the shipped `Minzo Dev` is `minzo`) and name the file after it, so an agent installed
on a branded server is named for the brand. `configure` also stores the server's application name in
`agent.json` (`brand`), and `service install` puts it in the service's display name and description,
for example `Acme agent`. The names are fixed when the agent is installed: the updater replaces
the file in place, so changing the branding later renames nothing. The install scripts too keep the name of an agent that is already in the folder. To rename one, remove its service from the agent's folder (`sudo ./<product>-client service uninstall`; on Windows `.\<product>-client.exe service uninstall` in an elevated PowerShell), delete the old `<product>-client` file, and run the install script again there. An agent older than 1.0.7 needs `MZ_AGENT_CONFIG_DIR` set to its folder for this, or the command removes the host's default agent service instead. `service install` and `uninstall` never replace or remove a systemd unit or launchd plist the agent did not write, or a Windows service that does not run a `*-client.exe`, and refuse a Linux service account that is root, so a product name such as `docker` cannot take over another service. Control characters in the application name are dropped before it reaches the service definition.
Some names stay `minzo` on every install, because agents of every version depend on them: the
download names (`minzo-client-linux-amd64` and so on), the `minzo-client <version>` line that
`version` prints and the updater checks, and the `MZ_`/`MINZO_TOKEN` environment variables that
pipelines and scripts read.

`service status`, `start`, `stop` and `restart` act on the service named for the config folder —
`minzo` for a default install, `minzo.<pool>.<name>` for a self-contained one, or the branded
`<product>` names above — so the same command
controls the right agent whichever install it is, and on any OS. The config folder is found without
help: since agent 1.0.7 the program looks for `agent.json` in its own folder before the OS default, so
`./minzo-client service status` in an agent's folder is enough. Only `run` does not look there, because jobs of a default install may write the program's folder: run an agent by hand with `--config-dir .`. An older agent needs
`MZ_AGENT_CONFIG_DIR="$PWD"` in front, or it answers that the unit `minzo` could not be found. `status` prints to the console and
returns `0` even when the service is stopped; `start`, `stop` and `restart` need root on Linux. On
Windows all four need Administrator, and on macOS none needs root.
They are a thin wrapper over the OS tools below.

`configure` flags:

| Flag | Required | Meaning |
|---|---|---|
| `--url` | yes | Server URL. Must be `https://` unless `--insecure-dev` is set |
| `--token` | one of these three | Registration token (`mz_…`) on the command line. Readable by any local user through `/proc/<pid>/cmdline` and logged by sudo, so prefer `--token-file` or `MINZO_TOKEN` |
| `--token-file` | one of these three | Read the token from this file, trimming surrounding whitespace |
| `MINZO_TOKEN` (env) | one of these three | The token, read from the environment when neither flag is given. `/proc/<pid>/environ` is owner-only |
| `--pool` | yes | Pool to join. Must be in the token's `allowedPools` |
| `--name` | no | Agent name, unique per pool ignoring case: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`. Also the resource name in environments. Default: the host name |
| `--work` | no | Work folder. Default: `_work` beside the minzo-client executable; relative values are resolved beside it |
| `--environment` | no | One environment to join as a `virtualMachine` resource: a bare name, which must match exactly one of the token's environments, or `project/environment`. When the agent's pool is already a resource of that environment, the agent is there through its pool and gets no resource of its own |
| `--tags` | no | Comma-separated tags of this agent, for example `iis,web`. A deployment with `resourceType: pool` selects the agent by them, in every environment its pool is a resource of. With `--environment` they are that resource's tags too. Nothing else sets an agent's own tags: to change them, run `configure` again. A comma always separates two tags. A tag cannot be `none`, start with `!` or contain `$(`, because deployments select with those ([yaml-reference.md](yaml-reference.md#tag-rules)); the server refuses it |
| `--capability` | no | `key=value` capability, reported with the detected ones. Repeatable |
| `--env` | no | Name of an environment variable whose value now is saved in `env.json` for every job. Repeatable. `PATH` is always saved |
| `--no-env` | no | Save nothing, not even `PATH`, and remove an `env.json` from an earlier `configure`. Not together with `--env` |
| `--insecure-dev` | no | Allow an `http://` URL. Development only |

What `configure` does:

1. Resolves the token: `--token` if set, else `--token-file`, else `MINZO_TOKEN`. An empty `--token-file` is an error; it does not fall back to `MINZO_TOKEN`. Checks the flags. It refuses an `http://` URL without `--insecure-dev`, and a host name that breaks the name rule when `--name` is not given. It also refuses: a token with quotes, spaces or line breaks in it; an empty `--work`; a URL with spaces around it, a user name or password, a `?` or `#` part, or a port outside 1–65535. A token (`mz_…`) that shows up in any message it prints is masked as `mz_***`.
2. Creates the config folder and the work folder, and checks that it can write the config folder. A failure here stops it before it spends a token use. On Windows it also protects both folders ([Credentials storage](#credentials-storage)).
3. Calls `POST /api/agent/v1/register`. A network error or a `5xx` answer is retried, up to 5 attempts, waiting 1 s and doubling. Any other error stops it with the server's message. An answer that is not from the agent API (not JSON, or a web page's error such as a proxy's 404) is not retried: it stops with a hint to check `--url`. Each attempt times out after 30 s.
4. Writes `agent.json`, `agent.key`, `seal.key` and `env.json`, and creates an empty `.env` unless one exists. If this fails after registration, configure again.

Exit codes of `minzo-client`:

| Code | Meaning |
|---|---|
| `0` | Done, or stopped by a signal or the service manager |
| `1` | Failure, including a refused registration |
| `2` | Usage error |
| `3` | `run`: the server refused the agent's credential. Run `configure` again. The Linux and Windows services do not restart on this code; the macOS LaunchAgent restarts once a minute (TD-210) |
| `4` | `run`: an update is in place. The service manager restarts the agent, which then runs the new version |

`run` logs to standard error. As a Windows service it logs to the Windows Event Log instead (Application log, source `minzo`). As a macOS LaunchAgent its standard error goes to `~/Library/Logs/minzo.log`.

## Linux install

### cloud-init

[deploy/client/cloud-init.yaml](../deploy/client/cloud-init.yaml):

```yaml
#cloud-config
groups:
  - docker
users:
  - default
write_files:
  - path: /root/agent-bootstrap.env
    permissions: '0600'
    owner: root:root
    content: |
      MZ_URL=https://ci.example.internal
      MINZO_TOKEN=mz_REPLACE_ME
      MZ_POOL=linux-docker-prod
      MZ_ENVIRONMENT=production
      MZ_TAGS=docker,orders
runcmd:
  - set -eu
  - set -a; . /root/agent-bootstrap.env; set +a
  - |
    product="$(curl -fsSL -H "X-Requested-With: minzo" "$MZ_URL/api/org/identity" | sed -n 's/.*"product":"\([a-z][a-z0-9-]*\)".*/\1/p' || true)"
  - product="${product:-minzo}"; exe="/opt/$product/$product-client"
  - id -u "$product" >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin --groups docker "$product"
  - install -d -o "$product" -g "$product" -m 0755 "/opt/$product"
  - curl -fsSL "$MZ_URL/download/minzo-client" -o "$exe"
  - >-
    test "$(sha256sum "$exe" | awk '{print $1}')" =
    "$(curl -fsSL "$MZ_URL/download/minzo-client.sha256" | awk '{print $1}')"
  - chmod 0755 "$exe"
  - chown "$product:$product" "$exe"
  - install -d -o "$product" -g "$product" -m 0750 "/var/lib/$product"
  - >-
    "$exe" configure --url "$MZ_URL"
    --pool "$MZ_POOL" --environment "$MZ_ENVIRONMENT" --tags "$MZ_TAGS"
    --work "/var/lib/$product"
  - shred -u /root/agent-bootstrap.env
  - '"$exe" service install'
  - systemctl enable --now "$("$exe" service name)"
```

What it does:

1. Writes the settings, including the registration token, to a root-only file (`0600`), and reads the server's product name (`minzo` when the server is unbranded or older).
2. Creates the `<product>` system user in the `docker` group, before `configure`, which gives it `agent.key`.
3. Downloads the agent binary from the server as `/opt/<product>/<product>-client` and checks its SHA-256.
4. Registers: pool `linux-docker-prod`, environment `production` with tags `docker,orders`.
5. Shreds the settings file, so the token does not stay on disk.
6. Installs the systemd unit, then enables and starts the service the agent names.

### systemd

`minzo-client service install`, run as root:

1. Creates the system user `minzo` when it is missing (`useradd --system`, no home folder created, shell `/usr/sbin/nologin`). It never adds the user to other groups, such as `docker`.
2. Gives the work folder, `agent.key`, `env.json` and `.env` to `minzo`, without following links. The config folder and `agent.json` stay owned by root and read-only to the service: install reads the work folder from `agent.json` as root, so the service account, and the jobs it runs, must not be able to change it. File modes are not changed, and nothing else in the folders.
3. Writes `/etc/systemd/system/minzo.service` and runs `systemctl daemon-reload`. It does not start the service.

Running it again updates the unit. Without `systemctl` or `useradd` it fails and suggests running `minzo-client run` under your own supervisor. `minzo-client service uninstall` runs `systemctl disable --now minzo` and deletes the unit; when there is no unit it does nothing.

**SELinux.** Oracle Linux, RHEL and Fedora turn SELinux on, and it forbids systemd to start a program that is labelled as a home file, such as an agent under `/home`: the service stops with `203/EXEC` and `Permission denied`, while `minzo-client run` by hand works. Since agent 1.0.6, `service install` runs `chcon -t bin_t` on the program and its folder when SELinux is on, in every kind of Linux install; a self-update's new file takes the label from the folder. A `chcon` that fails prints its reason and does not stop the install. For an older agent, run it yourself in the agent's folder, then restart the service:

```bash
sudo chcon -t bin_t "$PWD" "$PWD"/*-client
```

A full relabel of the system, or `restorecon` on the folder, brings the old label back. To keep it through that too, save it as a rule (`semanage` is in the `policycoreutils-python-utils` package):

```bash
sudo semanage fcontext -a -t bin_t "$PWD(/[^/]*-client)?"
```

The unit runs `minzo-client run` as `minzo` with `Restart=on-failure` and `RestartPreventExitStatus=3`, so a refused credential does not restart in a loop. `KillMode=mixed` and `TimeoutStopSec=300` give a running job its stop grace and report ([Running jobs](#running-jobs)); systemd then kills what is left in the service's cgroup. The repository ships the unit for the default paths as [deploy/client/minzo.service](../deploy/client/minzo.service).

```bash
sudo systemctl status minzo
sudo journalctl -u minzo -f
sudo systemctl restart minzo
```

Manual install on an existing host follows the same steps: download the binary, run `minzo-client configure` as root, then `minzo-client service install` and `systemctl enable --now minzo`. Either order of `configure` and `service install` leaves the key readable by the service. `deploy/client/install-agent.sh` instead does a **self-contained** install in one run, run as root (the binary, `_work` and the config all land in the script's own folder, owned by and run as the user who runs the install — see [Self-contained install](#self-contained-install-several-agents-on-one-host)): `install-agent.sh <server url> <registration token> <pool> [agent name] [tags]`. Pass the token as `-` to read it from stdin instead of argv (`echo "$MZ_TOKEN" | sudo ./install-agent.sh <server url> - <pool>`); `install-agent.ps1` reads `$env:MINZO_TOKEN` when `-Token` is omitted. Run `install-agent.sh` on an interactive terminal with only the server URL, or with no arguments, and it prompts for whatever is missing — server URL, pool, agent name (default the host name), tags (optional), then the registration token (hidden, never in argv). Passing all the arguments stays the non-interactive path. With a required value missing and no terminal attached, it prints the usage line and exits `2` instead of prompting, so cloud-init and user-data never hang. The script refuses a server URL that does not start with `https://`, with exit `2`, before it sends any request, because it runs the program it downloads as root; its downloads also refuse a redirect to anything but `https`. It downloads to a new temporary folder only root can write, checks the SHA-256 there, and only then installs the program into the agent folder.

Linux prerequisites:

- outbound HTTPS to the server and to the object-storage endpoint
- `git` 2.31 or later on `PATH`, only for jobs that check out code (a deployment job does not unless it has a `checkout` step); 2.35 or later for a sparse checkout
- `bash`
- `python` on `PATH` for `PythonRun@1`. There is no `python3` fallback, so on Debian and Ubuntu install `python-is-python3` or set `pythonInterpreter`
- Docker, only for container jobs. Add `minzo` to the `docker` group yourself, as the cloud-init example does.

## Windows install

### user-data

[deploy/client/user-data.ps1](../deploy/client/user-data.ps1):

```powershell
<powershell>
$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$url      = 'https://ci.example.internal'
$token    = 'mz_REPLACE_ME'
# The server's product name; the agent's file, folder and service are named after it.
$product = 'minzo'
try {
    $p = (Invoke-RestMethod -UseBasicParsing -Headers @{ 'X-Requested-With' = 'minzo' } "$url/api/org/identity").product
    if ($p -cmatch '^[a-z][a-z0-9-]*$') { $product = $p }
} catch {}
# Only Administrators can write under Program Files, so no other user can replace the binary
# the LocalSystem service runs.
$agentDir = "C:\Program Files\$product"
$agentExe = "$agentDir\$product-client.exe"

New-Item -ItemType Directory -Force -Path $agentDir | Out-Null
Invoke-WebRequest -UseBasicParsing "$url/download/minzo-client.exe" -OutFile $agentExe
# ... checks the download's SHA-256 against minzo-client.exe.sha256

$env:MINZO_TOKEN = $token   # keep the token out of the command line
& $agentExe configure --url $url `
    --pool windows-iis-prod --environment production --tags 'iis,web' `
    --work 'D:\ci\_work'
if ($LASTEXITCODE -ne 0) { throw "$product-client configure failed ($LASTEXITCODE)" }

& $agentExe service install
if ($LASTEXITCODE -ne 0) { throw "$product-client service install failed ($LASTEXITCODE)" }
Start-Service (& $agentExe service name)
</powershell>
```

The token stays readable in the instance's user-data for the life of the VM. Give Windows fleet tokens a short expiry and a tight `maxUses`, and revoke them after the rollout.

### Windows service

`minzo-client service install`, run as Administrator, creates or updates the SCM service `minzo` (`<product>` for a branded install). Elevated `configure` and the service mode were checked by hand only; the automated Windows runner is TD-13.

| Setting | Value |
|---|---|
| Display name | `<brand> agent`, from the server's application name at `configure` (`Minzo agent` from an older server) |
| Start type | Automatic (delayed start) |
| Account | `LocalSystem`, which IIS management needs |
| Command | `"<path>\minzo-client.exe" run` |
| Recovery | Restart after 5 s, 3 times; the failure count resets after 1 day |
| Non-crash failures | No restart. An exit with a non-zero code, such as `3`, is one; exit `4`, after an update, counts as a crash, so the new version starts |
| Event Log | Source `minzo` in the Application log |

It does not start the service. `minzo-client service uninstall` stops and deletes the service and removes the event source; when there is no service it does nothing.

```powershell
Get-Service minzo
Restart-Service minzo
& 'C:\Program Files\Minzo\minzo-client.exe' version
Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='minzo'} -MaxEvents 50
```

Keep the binary in `C:\Program Files\<product>` for the fleet install above: only Administrators can write there, so no other user can replace what the service runs. `deploy/client/install-agent.ps1` instead does a **self-contained** install under `-Dir` (default the script's own folder), with the config and `_work` there and a per-agent service named `minzo.<pool>.<name>` (see [Self-contained install](#self-contained-install-several-agents-on-one-host)), from an elevated PowerShell (`-Url`, `-Token` and `-Pool` are required; `-Name`, `-Dir`, `-Work`, `-Environment`, `-Tags` and `-InsecureDev` are optional). Run it on an interactive console with only `-Url`, or with no parameters, and it prompts for whatever is missing — a missing `-Url` or `-Pool`, the agent name (default the computer name), the tags (optional), then `-Token` read as a secure string; in a non-interactive session a missing required value throws instead of prompting. The script refuses a `-Url` that does not start with `https://` before it sends any request; `-InsecureDev` is the only exception, allows `http://` and also passes `--insecure-dev` to `configure`. Its requests follow no redirect. The Windows binary **embeds MinGit** (ADR 0034, TD-101): when no `git` is on `PATH`, the agent unpacks the bundled git under `<work>/_externals` and puts it on `PATH` at startup, so checkout works with no Git install. A `git` already on `PATH` wins. The bundled git supplies no `bash`, so install Git for Windows 2.31 or later (2.35 for a sparse checkout) only to run `BashScript@1`, whose bash the agent finds and reports as the `bash` capability. WSL bash is not used.

The service accepts Stop and Shutdown. A Stop is a stop signal: while a job winds down, the service reports `StopPending` with a checkpoint every 10 s, so the service manager keeps waiting. Shutdown kills the running job at once and sends one `complete` attempt.

## macOS install

> Built in batch macOS and not yet run on a real Mac (TD-212). The LaunchAgent, the `xcode` capability and the Apple tasks are tested on Linux against fake `launchctl`, `xcodebuild` and `security` programs.

On macOS the agent runs as the build user, not as a service account: Xcode signs with that user's keychains and runs simulators in that user's session. Give the build user automatic login, so the session exists after a restart, and run everything below as that user, not with `sudo`.

The server does not serve a macOS binary. Build one on any machine with Go, from `deploy/client`:

```bash
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o minzo-client-darwin-arm64 ./cmd/minzo-client
```

Use `GOARCH=amd64` for an Intel Mac. A file fetched with a browser carries the quarantine attribute; remove it with `xattr -d com.apple.quarantine`. Then:

```bash
mkdir -p ~/bin && cp minzo-client-darwin-arm64 ~/bin/minzo-client
~/bin/minzo-client configure --url https://ci.example.internal --token mz_REPLACE_ME --pool macos-builds
~/bin/minzo-client service install
```

`configure` writes `agent.json`, `agent.key` (mode `0600`) and `env.json` to `~/minzo`; `_work` defaults beside the executable.

### LaunchAgent

`minzo-client service install` refuses to run as root. It:

1. Writes `~/Library/LaunchAgents/minzo.plist`. The plist runs `<binary> run` with `MZ_AGENT_CONFIG_DIR` set to the config folder and `PATH` as it was during install, because launchd's own `PATH` lacks folders such as Homebrew's. It starts at load and restarts after a failure exit, at most once a minute. On a stop launchd sends SIGTERM and, after 300 s, SIGKILL, which gives a running job its stop grace ([Running jobs](#running-jobs)). `ProcessType` `Interactive` keeps macOS from throttling builds as background work. Standard error goes to `~/Library/Logs/minzo.log`.
2. Boots out a loaded `minzo` and runs `launchctl bootstrap gui/<uid>` on the plist, which starts the agent.

Running it again rewrites the plist and restarts the agent. `minzo-client service uninstall` boots the agent out and deletes the plist; without a plist it does nothing. The agent runs only while the user is logged in. launchd cannot spare one exit code, so after a refused credential (exit `3`) the agent starts again, and then keeps trying to sign in until you run `configure` again or uninstall it (TD-210).

```bash
launchctl print gui/$(id -u)/minzo
launchctl kickstart -k gui/$(id -u)/minzo    # restart
tail -f ~/Library/Logs/minzo.log
```

macOS prerequisites:

- outbound HTTPS to the server and to the object-storage endpoint
- `git` 2.31 or later on `PATH`; the one of Xcode or the Command Line Tools is new enough
- Xcode for the Apple tasks, selected with `sudo xcode-select -s /Applications/Xcode.app`. `XcodeBuild@1` picks another installed Xcode by version from `XCODE_<version>_DEVELOPER_DIR`, an agent environment variable or a pipeline variable, or by path with `xcodeVersion: specifyPath`.

On macOS the installers `InstallGo@1`, `InstallNode@1`, `InstallDotNet@1`, `InstallDocker@1`, `InstallHelm@1` and `InstallKubectl@1` download macOS builds. `InstallPython@1` downloads PyPy but not CPython, whose macOS builds install system-wide with `sudo`; it takes CPython only from the tool cache (TD-213). `ImageSign@1` refuses macOS. The tasks whose pages list only Linux and Windows have not been checked on macOS, and none of the tasks was run on a real Mac.

## Self-contained install (several agents on one host)

By default a host runs one agent at fixed, shared paths: the `minzo` systemd unit under the `minzo`
system user, the one `minzo` Windows service, the OS default config folder. That is the right posture
for an unattended fleet VM, and it is unchanged. But to run **several agents on one build box** — say
one per pool — use the **self-contained** install instead, which is what `install-agent.sh` and
`install-agent.ps1` now do (ADR 0066): the binary, `_work` and the config all live under one folder you pick, owned by and
(on Linux and macOS) run as the user who installs it. Put the script in another folder for another
agent.

Which install you get is decided by one fact: **is the config folder the OS default, or a folder you
chose?** A chosen folder — `MZ_AGENT_CONFIG_DIR` set, which the scripts do, or a program with its
`agent.json` beside it — selects the self-contained shape. Nothing about a default-folder install changes.

| | Default (fleet) install | Self-contained install |
|---|---|---|
| Config folder | `/etc/minzo`, `%ProgramData%\minzo`, `~/minzo` | the folder you install into |
| Service name | `minzo` | `minzo.<pool>.<name>` |
| Linux run-as | `minzo` system user, hardened unit | the installing user (`$SUDO_USER`), no hardening so a step can `sudo` |
| Windows account | LocalSystem | LocalSystem (a service cannot run as a user without that user's password; the name and folder are per-agent) |
| macOS | the build user's LaunchAgent | unchanged, one LaunchAgent label per agent |
| Several per host | no | yes — one folder per agent |

```bash
# two Linux agents on one box, in two pools
mkdir ~/agent-linux   && cd ~/agent-linux   && curl -fsSL https://ci.example.internal/download/install-agent.sh -o install-agent.sh && sudo bash install-agent.sh https://ci.example.internal mz_... linux
mkdir ~/agent-docker  && cd ~/agent-docker  && curl -fsSL https://ci.example.internal/download/install-agent.sh -o install-agent.sh && sudo bash install-agent.sh https://ci.example.internal mz_... docker
```

```powershell
# two Windows agents on one box
.\install-agent.ps1 -Url https://ci.example.internal -Token mz_... -Pool windows -Dir C:\agents\win-a
.\install-agent.ps1 -Url https://ci.example.internal -Token mz_... -Pool iis     -Dir C:\agents\iis-b
```

The service is named `minzo.<pool>.<name>` — the pool and agent name from `agent.json`, both already
limited to `A-Za-z0-9._-`, so manage it from the agent's folder or the usual way:

```bash
./minzo-client service status
sudo ./minzo-client service restart
sudo systemctl status minzo.linux.web-01
sudo journalctl -u minzo.linux.web-01 -f
```

```powershell
Get-Service minzo.windows.web-01
Restart-Service minzo.windows.web-01
```

On Linux `minzo-client service install` runs as root (it writes `/etc/systemd/system`, and labels the
program when [SELinux](#systemd) is on) but writes a unit
that runs as `$SUDO_USER`, and gives that user the folder so the service can read its own key; it
creates no `minzo` system account and drops `NoNewPrivileges`/`ProtectSystem`, so a pipeline step can
`sudo`. The folder (`--config-dir`) is baked into the unit's `ExecStart` and into the Windows service's
command line, because neither inherits the install-time environment; the macOS plist keeps setting
`MZ_AGENT_CONFIG_DIR`.

> **Uninstall before you rename.** `service uninstall` reads the service name back from `agent.json`. If
> you reconfigure an agent to a new pool or name and then uninstall, it removes the unit for the *new*
> name and leaves the old one. Uninstall first, then reconfigure.

## Credentials storage

`configure` writes these files to the config folder: `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows, `~/minzo` on macOS. A command typed for a program with an `agent.json` beside it uses that folder instead (not `run`), and `MZ_AGENT_CONFIG_DIR` overrides both. Each file is written to a temporary file and renamed into place.

| File | Contents | Protection |
|---|---|---|
| `agent.json` | Server URL, agent id, name, pool and pool id, work folder (made absolute), `--capability` values, heartbeat and poll intervals, the install id that names the containers of [container jobs](#container-jobs), and the server's application name (`brand`) | Linux: mode `0644`, owner root |
| `agent.key` | Ed25519 private key in PKCS#8 PEM; the server stores only its public key | Linux: mode `0600` from creation, owner `minzo`. macOS: mode `0600`, owner the build user. Windows: SYSTEM and Administrators only |
| `seal.key` | X25519 private key in PKCS#8 PEM. The server seals each claim's secrets and connection auth to its public key, so only this agent opens them ([api/agent-protocol.md](api/agent-protocol.md#sealed-secrets)) | As `agent.key` |
| `env.json` | Configure-time PATH and variables explicitly selected with repeatable `--env`; `--no-env` removes it | Mode `0600`; service account only (SYSTEM and Administrators on Windows) |
| `.env` | Variables the operator adds for every job, one `NAME=value` per line. `configure` creates it empty when it is missing and never writes into it or overwrites it | Mode `0600`; service account only (SYSTEM and Administrators on Windows). The agent makes an older `0644` file private at its next start |

**`.env`.** Edit the file beside `agent.json` to give every job an environment variable, such as a `PATH` with custom tool folders or a `LANG`. Blank lines and lines that start with `#` are skipped; one pair of single or double quotes around a value is removed; nothing is expanded, so `$HOME` stays the text `$HOME`. At start the agent sets each variable in its own environment, over the service's, so every job inherits it; a `PATH` here replaces the whole `PATH`. The log names the variables it loaded and never their values. A line with no `=`, a name that is not letters, digits and `_` (not starting with a digit), or a name that starts with `MZ_` (the agent's own settings, such as its server and its credentials) is ignored with a warning. The file is read once at start, so restart the agent after a change. `.env` is the file to edit; `env.json` is only the snapshot `configure` took, and it is applied first, so a variable in `.env` wins.

On Linux, `configure` run as root gives `agent.key`, `seal.key`, `env.json` and `.env` to `minzo` when that user exists; otherwise `service install` does it.

**`seal.key`.** `configure` makes it and sends its public half at registration (`sealKey`). An agent configured before seal keys makes one at its next start, keeps it beside `agent.key` and sends it with `POST /api/agent/v1/seal-key`; it sends it again at every start, and the server keeps only the first. Where the agent cannot write its config folder, as in the hardened default Linux unit, it logs a warning and runs on without one, and the server sends it secrets in plain until `configure` runs again as root, or refuses to with `MZ_REQUIRE_SEALED_SECRETS` ([configuration.md](configuration.md)). A lost or replaced `seal.key` fails every job with secrets with `the job's secrets could not be opened with this agent's seal key`: run `configure` again. A server older than seal keys refuses `sealKey` at registration; `configure` then registers without it and keeps no `seal.key`.

Example `agent.json`:

```json
{
  "url": "https://ci.example.internal",
  "agentId": 57,
  "poolId": 4,
  "name": "web-01",
  "pool": "windows-iis-prod",
  "work": "D:\\ci\\_work",
  "capabilities": {},
  "heartbeatSeconds": 10,
  "pollWaitSeconds": 30,
  "installId": "5f0c2a9e41b37d6c8e2f90a1b4c7d3e6",
  "brand": "Minzo Dev"
}
```

Do not clone a configured agent or bake `agent.key` into a VM image. Configure each machine with the registration token instead.

The agent signs a request to `POST /api/agent/v1/token` with the key and gets an access token, `mza_` followed by 43 characters, that is valid for one hour. It asks for a new one when less than 5 minutes are left, and keeps it only in memory. The server stores only the token's SHA-256. The access token works only on the agent API; it is never valid for the user API, git or object storage. Git goes through the job-token proxy, and artifacts use presigned URLs. See [security.md](security.md#token-types-and-lifetimes).

An agent built before the key sign-in (ADR 0033) has a secret instead, `mzs_` followed by 43 characters, in `credentials.json`. It keeps working. Once that agent is updated, it exchanges the secret for a key at its next start and then removes the file.

## Building and publishing agent binaries

`deploy/client/build-agents.sh` builds the versioned agent files you import on the dashboard. Run it from `deploy/client` in the `golang:1.27.5` image:

```sh
docker run --rm -e VERSION=1.0.3 -v "$PWD:/src" -w /src golang:1.27.5 sh build-agents.sh
# Windows Git Bash: stop the /src path mangling
MSYS_NO_PATHCONV=1 docker run --rm -e VERSION=1.0.3 -v "$(pwd -W):/src" -w /src golang:1.27.5 sh build-agents.sh
```

It writes only versioned files into `deploy/client/dist/` (wiped and recreated each run, so the client folder itself stays clean):

| File | What it is |
|---|---|
| `minzo-client-linux-amd64-<VERSION>` | Linux x64 agent, static, no cgo |
| `minzo-client-windows-amd64-<VERSION>.exe` | Windows x64 agent, with version details, the Minzo Dev icon (`cmd/minzo-client/minzo.ico`) and **embedded MinGit** for checkout ([Externals](#externals)) |
| `minzo-client-linux-amd64-<VERSION>.tar.gz` | Linux package: a folder `minzo-client/` with the binary (under its bare name `minzo-client-linux-amd64`), `minzo.service` and `install-agent.sh` |
| `install-agent-<VERSION>.sh`, `install-agent-<VERSION>.ps1` | The install scripts |

There are no unversioned copies and no `.sha256` or `.version` sidecars: the dashboard computes each file's SHA-256 itself and reads the version from the file name.

`VERSION` sets the version stamped into both binaries and into every file name, for example `-e VERSION=1.0.3` on the `docker run` line. Bump it for every build: a version already imported cannot be imported again (`409`), and agents only update to a newer one. The default is `1.0.1`; it may hold letters, digits, `.`, `+` and `-`. The leading numbers also set the Windows file version. The script checks that the Linux binary reports `minzo-client <VERSION>`. For the Windows binary it downloads MinGit (pinned version and sha256 in `build-agents.sh`, kept equal to `gitBundleVersion` in `internal/agent/mingit.go` and the git-for-windows source tag in `NOTICE`) and builds with `-tags mingit` to embed it, so the build machine needs outbound HTTPS to the git-for-windows release; a plain `go build` without the tag embeds nothing.

### Importing a build on the dashboard

The dashboard is the only way to publish agent binaries, with no server rebuild and no restart
(ADR 0058). A holder of `binaries.manage` opens
**Agent binaries > Versions**, drops in the files of one version from `dist/`, and the server keeps
them in the artifact bucket. `build-agents.sh` already puts the version in each file name, where
`<version>` is one to four dotted numbers with an optional alphanumeric suffix holding no dot, such
as `1.4.0` or `1.4.0-rc1`, so the files are imported as they are.

Each is then served both under the name it was imported as and under its unversioned name, which
resolves to the default version when one is set (**Set as default** on the Versions tab) and holds
that file, else to the newest imported version. A file is never replaced: importing the same file
into the same version again answers `409`, because overwriting an object an agent is part-way
through downloading would break that agent's checksum. Import a new version instead.

> **Import the version your fleet runs today before you import a newer one,** so you can roll the
> fleet back to it. The server image carries no agent binaries to fall back to.

**The server does not check that a binary is the version its name claims.** `build-agents.sh` stamps
the version into the binary, but the server never runs it: it checks the name and the file's leading
bytes, and that is all (TD-289). The first agent told to
update is what verifies it: it runs `<new binary> version` and, on a mismatch, keeps its old
binary and reports the failure, which appears as a failure count on the version row. **Watch that
count before updating the rest of the fleet.** Nothing verifies the install scripts or the
`.tar.gz` at any point — see [security.md](security.md).

Each file (one platform) is deleted on its own from the same screen: a binary when no agent of its
os/arch reports or has requested that version, a script or package at any time. The version row goes
once its last file is deleted. A delete blocked by an agent answers `409` naming the counts.
Deleting the newest is allowed, so a bad upload can always be removed. Agents already running a
deleted version keep running; they simply cannot be sent back to it.

### The server's agents/ folder

`deploy/server/agents/` holds only `install-agent.sh` and `install-agent.ps1`, which the image copies
to `MZ_AGENT_DIR` and serves at `/download/` while no script version is imported. Never put agent
binaries there; import them on the dashboard. The two scripts are not in git, so a
server image built straight from a clone has an empty folder and `/download/install-agent.sh` answers
`404` until you import the scripts or copy them in from `deploy/client` before the build.
`make-deploy-bundle.ps1` maintains the folder: each run
copies the two scripts from `deploy/client` into it when their SHA-256 differs, and the deploy bundle
it writes carries those two scripts in `agents/` (from `deploy/client` at the bundled ref) and nothing
else from that folder.

### Which version an update goes to

With no version named, the target is the default version when one is set and holds a binary for the
agent's platform, else the newest the server holds, and an update is requested only for an agent
whose version is older than that target. An agent already on a newer build is not moved down. Versions compare by their leading dotted numbers, so `1.2.10` is newer
than `1.2.9`. `dev` counts as older than any numbered version. The single-agent request answers
`409` for an agent that is not older, and the pool request skips it.

With a version named — the **Version** list in the update dialog — an agent is sent to exactly
that version, **including an older one**, which is the rollback. The pool request then asks every
agent not already running it, not only the ones that are behind. A heartbeat offers the version the
agent was asked for, never a different one.

## Updating agents from the dashboard

An administrator with `agents.update` chooses **Update agent** or **Update all agents** for a pool.
A busy agent finishes its job, drains, downloads the version it was asked for, verifies SHA-256, stages it,
and exits for its service manager to restart. The dashboard shows pending, updating, done or failed,
and **Rolling back** in place of Updating when the version it is going to is older than the one it reports.
The old executable is kept as `.old` until the agent next starts, which removes it. If the replacement does not print the offered version, or any
other step fails, the old binary stays in place, keeps running and the failure shows on the
Agents page. A pending update keeps the agent from taking jobs until it updates or reports a
failure; an agent built before this feature ignores the request, so it stays drained (there is no
cancel; delete and re-register it, or update it by hand). A self-contained install made by
`install-agent.sh` or `install-agent.ps1` ([Self-contained install](#self-contained-install-several-agents-on-one-host))
owns its whole folder as the installing user, so the running agent can replace its own binary there; the
hardened fleet install keeps its product folder (`/opt/minzo`, `C:\Program Files\Minzo`) writable only by
the service account for this purpose.

## Heartbeat, long-poll and the watchdog

The agent runs two loops. It starts polling only after its first heartbeat is accepted, because a claim needs the agent online.

**Heartbeat** (every `heartbeatSeconds`, 10 s): `POST /api/agent/v1/heartbeat` sends the status (`idle` or `busy`) and the current dispatch. The capabilities go with every heartbeat until one carrying them is accepted. The response carries a `cancel` list and a `drain` flag. After 3 failures in a row the agent logs one warning and keeps trying. The server decides whether the agent is lost.

**Poll**: `GET /api/agent/v1/jobs/next?wait=30` is a long-poll. The server answers `204` after 30 s with no work, or returns a job message as soon as a dispatch is claimed. On errors the agent backs off from 1 s up to 60 s, with ±20% jitter, and starts again from 1 s after a success. The agent polls only when it is idle: **one job at a time**.

**After a claim** the agent sends a `busy` heartbeat naming the dispatch and waits until one is accepted before it runs anything. From then the dispatch counts as started, so the server never hands it out again. When that heartbeat lists the dispatch in `cancel`, the server already failed or requeued it while the agent could not reach it, so the agent drops it without running it. It then runs the job ([Running jobs](#running-jobs)) and completes the dispatch with its job token, retrying network errors and `5xx` answers until the report deadline. When the server answers `401 job_token_invalid`, the dispatch is no longer the agent's: it drops the result and polls again. A stop signal that arrives before the start heartbeat is accepted completes the dispatch `Failed` with `the agent stopped before the job started`, instead of leaving it to fail as `AgentLost`.

**Deployment targets**: a dispatch for a VM deployment target is pinned to the target's agent and is offered only while the target's environment resource still belongs to that agent. The claim checks this under a lock in the same statement. An agent that re-registers without the environment, or whose resource an admin removed, therefore never gets that work; the watchdog fails it with `TargetRemoved` ([api/agent-protocol.md](api/agent-protocol.md#get-jobsnext-long-poll)).

**Drain**: while an agent is disabled, every heartbeat answers `drain: true` and the server offers it no work. The agent finishes its current job and stops polling; it keeps heartbeating, so it stays online. Enabling it resumes polling at the next heartbeat. A disabled agent's environment resources are left out of the deployments that start meanwhile, with a warning, and a queued deployment dispatch pinned to it fails with `AgentDisabled` ([deployment-strategies.md](deployment-strategies.md#removed-disabled-and-moved-targets)).

**Refused credential**: when the server answers a running agent with `401 unauthorized` (the agent was deleted, or re-registered from another `configure`), `run` logs "run minzo-client configure again" and exits with code 3. An agent that starts after that cannot get an access token: it logs one warning, `heartbeats are failing`, with `agent token request answered 401 Unauthorized`, and keeps trying. Run `configure` again in both cases.

**Wake-up**: a held poll keeps no database connection. Each server replica holds one `LISTEN mz_dispatch` connection. A trigger notifies it whenever a dispatch is queued, and it wakes every poll waiting on that pool. After the listener reconnects it wakes every held poll, because notifications sent while it was away are lost. When the server shuts down, held polls end at once with `204`.

**Lost claim**: if the claim response never reached the agent, the next heartbeat that does not name the dispatch, at least 30 s after the claim, puts it back in the queue, still pinned if it was pinned. When the dispatch or its run has a cancel request, it ends `Canceled` instead and is never offered again. A dispatch that started more than 30 s before such a heartbeat fails with `AgentLost` instead, so it is never run twice. This is the case when the agent restarts during a job. A claim already requeued 3 times fails with `AgentLost` on its next loss, so a job message that crashes agents before they start it stops cycling through the pool.

**Watchdog** (one server replica, the leader, every 15 s):

- An agent with no heartbeat for 45 s (`MZ_HEARTBEAT_TIMEOUT`) is marked `offline`. A heartbeat makes it online again.
- Every running dispatch of an offline agent fails with `result=Failed` and the issue `AgentLost`. In a rolling deployment this triggers the halt rule. See [deployment-strategies.md](deployment-strategies.md#7-agent-lost-during-a-deployment).
- Queued dispatches pinned to an agent that has been offline for 5 minutes fail with `AgentLost`. Outcome hooks (`on.failure`, `on.success`) are exempt: each waits for its agent for one job timeout after it was queued, and the scheduler then expires it.
- Queued deployment lifecycle dispatches pinned to a disabled agent fail with `AgentDisabled`. Queued dispatches whose deployment target is no longer a resource of the agent they are pinned to fail with `TargetRemoved`. Queued dispatches of a project that may no longer use the pool fail with `PoolNotAllowed`.
- When a running dispatch passes `timeout_at`, the server lists it in the `cancel` field of the agent's heartbeats. When it is still running `cancelTimeoutInMinutes` later, it fails with the issue `TimedOut`.
- Finishing a dispatch clears its job token.
- **Grace:** after a gap in its passes (its first pass on a new leader, or no complete pass for more than two ticks) the watchdog marks no agent offline until one heartbeat timeout has passed. Agents that kept running through a server or database outage then have time to report. Failing the work of agents that are already offline goes on during the grace.

An agent killed while the watchdog runs normally shows offline 45 to 60 s after its last heartbeat. After a leader change, add the time to hand over the lock (about 20 s when the leader's host dies) and the grace.

A network partition that cuts every agent off from every replica still marks the whole fleet offline once the grace ends (TD-40).

| Timer | Value | Side |
|---|---|---|
| Heartbeat interval | 10 s (`heartbeatSeconds`) | agent |
| Long-poll wait | 30 s (`pollWaitSeconds`); the HTTP client waits 10 s longer | agent |
| Other agent requests | 30 s timeout | agent |
| Poll and first-heartbeat back-off on errors | 1 s up to 60 s, ±20% jitter | agent |
| `configure` retries | up to 5 attempts | agent |
| `complete` and report retries | back-off as above until the job token's longest life, the stop deadline or a kill | agent |
| Offline threshold | 45 s (`MZ_HEARTBEAT_TIMEOUT`) | server |
| Watchdog tick | 15 s | server |
| Watchdog grace after a gap | one heartbeat timeout | server |
| Lost claim, requeued or failed | 30 s after the claim or the start | server |
| Queued dispatch pinned to an offline agent | fails after 5 min | server |
| Queued outcome hook waiting for its agent | one job timeout after it was queued | server |
| Log batch | 1 s after its first line, 200 lines, or the step's end | agent |
| Job timeout | `timeoutInMinutes` (default 60; 0 = max 360) | server, and the agent from the claim |
| Cancel grace | `cancelTimeoutInMinutes` (default 5; 0 = max 60) | server |
| Steps after a cancel | must end `cancelTimeoutInMinutes` minus 30 s after the cancel | agent |
| Process kill (Linux, macOS) | SIGTERM, then SIGKILL after 5 s | agent |
| Stop grace for the current step | 4 min after the first stop signal | agent |
| Reports after a stop | until 290 s after the first stop signal | agent |

## Workspace layout

```
<work>/                                   --work, e.g. /var/lib/minzo or D:\ci\_work
├── _temp/                                 $(Agent.TempDirectory): emptied at each job's start and end
├── _tool/                                 $(Agent.ToolsDirectory): tool installers, kept between jobs
├── _spool/<dispatchId>.jsonl              log lines waiting for upload, removed at job end
├── _tasks/<name>_<id>/<version>.zip       cached plugin task bundles; _tasks/_sdk/<version>/ the task SDKs
└── <pipelineId>/                          $(Pipeline.Workspace), <pipelineId> = $(System.DefinitionId)
    ├── s/                                 $(Build.SourcesDirectory): one checkout
    │   └── <alias>/                       several checkouts: s/<alias>
    ├── a/                                 $(Build.ArtifactStagingDirectory), recreated per job
    ├── b/                                 $(Build.BinariesDirectory)
    ├── TestResults/                       $(Common.TestResultsDirectory), recreated per job
    ├── drop/                              downloaded artifact: $(Pipeline.Workspace)/<artifact>
    └── templates/                         checkout with path: templates
```

- A pipeline's jobs share its workspace, so an agent reuses `s/` and `b/` from the pipeline's last job on that agent. `a/` and `TestResults/` are recreated for every job.
- `checkout` with `path:` is relative to `$(Pipeline.Workspace)`. The path must stay inside the workspace, must not be `a`, `b` or `TestResults` or inside them, and must not hold or sit inside another repository's checkout ([yaml-reference.md](yaml-reference.md#checkout)).
- `workspace.clean` deletes before the job: `outputs` the folder `b/`, `resources` the folder `s/`, `all` the whole workspace. See [yaml-reference.md](yaml-reference.md#jobs).
- Script tasks write their inline script to a file in `_temp`.
- At start, `minzo-client run` empties `_temp` and `_spool`, which a job running when the agent last stopped may have left.
- Secure files from `SecureFileDownload@1` go to the agent temp folder and are deleted at job end.
- Variables for these paths: [variables.md](variables.md).

### Tool cache

The installer tasks, such as `InstallGo@1` and `InstallNode@1`, keep each tool in
`_tool/<tool>/<version>/<arch>/`, with `<arch>` one of `x64`, `x86` or `arm64`. They write the
empty file `_tool/<tool>/<version>/<arch>.complete` last. A folder without that marker is a
download that did not finish: the next install removes it and fetches the tool again. A
complete copy is reused by every later job on the agent, so a cached version costs no download.
The .NET installer keeps its versions side by side in `_tool/dotnet/`, with one
`<packageType>-<version>.complete` marker per install. To free space, stop the agent and delete
folders from `_tool`; a later job downloads what it needs again. The installers download from
the upstream sites named on each task page until the server's externals mirror exists
(TD-101), so the agent needs outbound HTTPS to them.

Every installer download follows the same rules:

- Proxy: the agent honours `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` from the service's
  environment. Set them for the service, not in a pipeline.
- Certificates: the agent trusts the operating system's store: the Windows certificate store,
  or on Linux the system bundle, or `SSL_CERT_FILE` and `SSL_CERT_DIR` when set. Add an
  inspecting proxy's root certificate there.
- Retries: a network error, a 5xx answer, a 408 or a 429 is tried again, 3 attempts in all,
  waiting 1 s and then 2 s. Another 4xx answer, such as a 404 for a release that does not
  exist, fails at once. `InstallNode@1` takes its own retry count and delay.
- Completeness: a body shorter or longer than its `Content-Length` fails the attempt.
- Checksums: Go, Node.js, Helm and kubectl downloads are checked against the sha256 their
  sites publish (`<archive>.sha256`, `SHASUMS256.txt`, `.sha256sum`), Ruby source releases
  against the sha256 in the Ruby release index, and .NET downloads against the sha512 in the
  release index. The docker static archives have no published checksum, so `InstallDocker@1`
  warns that its download is not verified. A mirror that does not publish the checksum file
  (a 404, or a 403 as S3-style hosts answer for a missing file) gives a warning, not a failure. A checksum that does not match fails the install.
- https only: a download, its checksum and the release index must be `https`; plain `http`
  works only to `localhost`, and a redirect to plain `http` fails the step.
- Logs: a download URL is logged without its query string and user information, which may
  hold a signature or token.
- Requests carry the `User-Agent` `minzo-client/<version>`.
- Archives are extracted by the agent itself, entry by entry, with the same path and size
  checks as `FileExtract@1`: no `tar`, `unzip` or 7-Zip is needed on the agent.

## Running jobs

The executor is implemented in milestone M8 (ADR 0016). It runs `checkout` and the Tier 1 tasks built into the agent since M12 ([tasks/README.md](tasks/README.md)); any other task fails its step with `the task <name>@<version> is not available on this agent`.

- **One job at a time.** An agent claims one dispatch, runs it, completes it, and only then polls again. The server allows one running dispatch per agent. A deployment target that is busy delays its batch.
- **Steps.** For each step in order the agent evaluates `condition` (empty means `succeeded()`) with `Agent.JobStatus`, expands `$(var)` macros in the inputs and `env:`, builds the environment ([variables.md](variables.md#environment-variable-mapping)), and runs the task. It applies `timeoutInMinutes`, `retryCountOnTaskFailure` and `continueOnError`. A step past its timeout is stopped and fails with `the step timed out after N minutes`. A failed task step runs again up to `retryCountOnTaskFailure` times, at most 10; each attempt's log starts with `Attempt n of m`, and only the last attempt's variables and issues count. A step is never retried after its timeout, a cancel or a stop.
- **Step account.** Steps run as the agent's service account: `minzo` on Linux, LocalSystem on Windows, the build user on macOS. See [security.md](security.md#pipeline-code-on-the-agent).
- **Logs.** Each output line goes through the `##mz` parser, then the secret masker, then a spool file in `<work>/_spool`, from which one uploader sends batches: 1 s after a batch's first line, at 200 lines, or at the step's end. While the server cannot be reached the lines wait in the spool. A dispatch keeps at most 1,000,000 lines: the last one is a marker that says so, and the job gets a warning. See [logging-commands.md](logging-commands.md) and [api/agent-protocol.md](api/agent-protocol.md#post-dispatchesidlogs).
- **Process trees.** Each step process starts in its own process tree, which the agent can kill whole:
  - Linux and macOS: its own process group (`setpgid`). A kill sends SIGTERM to the group, then SIGKILL after 5 s. A process that leaves the group with `setsid` or `setpgid` escapes the kill (TD-55). On Linux systemd kills it when the service stops. On macOS launchd kills only the processes left in the agent's own process group, so such a process outlives the LaunchAgent.
  - Windows: a Job Object with kill-on-close, so the tree dies even when the agent does. The process starts suspended and resumes once it is in the Job Object.
  - A process a step leaves running in the background, such as a test service, lives until the job ends, so later steps can use it. The agent kills every step's tree at the end of the job. A background process that keeps the step's output open holds the step for 2 s at most after its main process exits. What it prints after that is discarded, not logged, and does not stop it.
- **Cancel.** A run cancel arrives in the heartbeat response's `cancel` list; the job's own timeout, counted from the claim, acts the same. The agent kills the job's process trees, runs the remaining steps whose condition is true with `canceled()` true within `cancelTimeoutInMinutes` minus 30 s, and completes `Canceled`. If the dispatch is still running `cancelTimeoutInMinutes` after the cancel request, the server fails it with `TimedOut`. See [api/agent-protocol.md](api/agent-protocol.md#cancel-and-timeout).
- **Stop.** The first stop signal (SIGINT or SIGTERM, or a Windows service Stop) ends the job poll. The current step may run on for up to 4 minutes; then it is killed. No further step runs. The job completes `Failed` with `the agent stopped before the job finished` when a step was killed or left unrun, else with its own result. The reports and `complete` must be done 290 s after the first stop, inside systemd's `TimeoutStopSec=300`. Then the agent exits.
- **Kill.** A second stop signal, a Windows Shutdown, or any `401` on a job report kills the job's process trees at once and skips the rest of the log drain. After a `401` the agent sends nothing more for the job, `complete` included; otherwise it sends one `complete` attempt.
- **Drain.** When a heartbeat response has `drain: true`, the agent finishes its current job and stops claiming new ones (implemented in M5).

## Restarting the machine

Since agent 1.0.11 a step can have the agent restart its machine: the `LinuxReboot` and `WinReboot` plugin tasks, `WinUpdates` with `reboot: true`, or your own plugin task that prints `##mz[task.restart delay=<seconds>;postDelay=<seconds>]<message>` ([logging-commands.md](logging-commands.md#taskrestart)). Only a plugin task step can restart the machine: a script step or a built-in task that prints the command fails.

- **After the job, never during it.** The rest of the job runs as usual. Once its result and logs are sent, the agent claims no job, waits `delay` seconds, logs the message and restarts the machine: on Linux with `systemctl reboot`, or `shutdown -r now` when that fails, each run by its full path; on Windows through the Windows API, at once, closing programs, with a planned maintenance reason. The agent claims nothing until the machine stops it. A canceled or failed job, or one whose result the server did not take, restarts nothing, and a stop signal or an agent update during the delay drops the restart. The agent runs one job at a time, so no other job is cut short.
- **Who may.** The agent checks when the step asks. On Linux it must run under systemd, as root; on Windows as a service whose account holds the right to shut down the system, such as LocalSystem, which `service install` sets. Otherwise the step fails with `task.restart: restarting the machine needs the agent installed as …`. A step in a container never restarts the machine. On Linux neither install runs as root: the default one runs as `minzo` and a self-contained one as the installing user. An agent that must restart its machine needs its unit run as root through a drop-in (`sudo systemctl edit <service>`, then `User=root` under `[Service]`); every step of its jobs then runs as root.
- **Back again.** Before the restart the agent writes `restart.json` beside `agent.json`, holding `postDelay` and the time. When it starts and finds the file, it logs `back after a restart`, sends its heartbeats, waits `postDelay` seconds before its first claim, and deletes the file. Where the agent cannot write its config folder, as in the hardened default Linux unit, whose `ProtectSystem=full` keeps `/etc` read-only even to root, only that wait is lost; add `ReadWritePaths=/etc/minzo` to the drop-in to keep it.
- **When it fails.** A restart call that fails, or a machine still up 10 minutes after the call, is logged in the agent's own log; the agent deletes the file and takes jobs again. The step that asked has already passed, so the later job is what finds out.
- **Checks after the restart.** Put them in a later job, with `dependsOn`, that runs on the same agent: a deployment job to the same virtual machine resource, or a job whose `pool.demands` hold `Agent.Name -equals <name>`. The agent is offline while the machine restarts. A queued dispatch pinned to an agent that has been offline for 5 minutes fails with `AgentLost` ([Heartbeat, long-poll and the watchdog](#heartbeat-long-poll-and-the-watchdog)), so for a deployment job keep `delay` and the boot together under that.

## Container jobs

Since 2026-10-29 a job can run its steps in containers on a Linux agent with Docker: `container:`, `services:` and step `target:` ([yaml-reference.md](yaml-reference.md#container-jobs), ADR 0030). The compiler gives such a job the demand `containerJobs`. Only an agent that runs container jobs reports that capability: on Linux, when the docker CLI is on its `PATH`. So a Windows or macOS agent, or an agent built before container jobs, never claims one; Windows container jobs are open item O6.

Requirements:

- The Docker CLI on the agent's `PATH` (the `docker` capability), and permission for the agent's account to use the Docker daemon: the `docker` group for `minzo` on Linux.
- Images reachable from the agent. A container resource's `endpoint` names a `registry` connection; the agent writes its login into the job's own docker config, never the host's.
- The job image must provide `tail`, because the job container is kept alive with `tail -f /dev/null`, and `sh` for tool lookups. A script step needs `bash` in the image, and a PowerShell step `pwsh`.
- An agent that itself runs in a container must have its work folder at the same path on the Docker host, because the daemon resolves the mounts there.
- An install id. `configure` writes a random `installId` to `agent.json` and keeps it when you configure the install again. An agent configured before container jobs keeps one in `<work>/.install-id`, made at its first start. The id keeps apart the containers of agents of different servers that share one Docker daemon.

What the agent does, in the `Initialize containers` step the server puts first in the job message (a record of kind `init`, after `Initialize job`). Every network and container gets the labels `mz.agent=<install id>` and `mz.dispatch=<dispatch id>`. Below, `<p>` is `mz_<install>_<dispatch>`, where `<install>` is the first 8 hex digits of the install id:

1. `docker network create <p>`.
2. The registry login of each `endpoint` into the job's docker config, `<Agent.TempDirectory>/docker`, as `Docker@1` does.
3. `docker pull` of each image, once.
4. For each service, by name: `docker run -e NAME … -d --name <p>_<name> --network <p> --network-alias <name> <ports> <volumes> <options> <image>`. When the service has a health check, from its image or its `options`, the agent waits until it reports `healthy`, at most 5 minutes; `unhealthy` or the time limit fails the step.
5. The job container: `docker create -e NAME … --name <p>_job --network <p> -v <work>:<work> -v <tools>:<tools>:ro -v <work>/_tasks:<work>/_tasks:ro <ports> <volumes> <options> --entrypoint tail <image> -f /dev/null`, then `docker start`. A step target other than the job container starts the same way as `<p>_job.<alias>`. `mountReadOnly` sets `:ro` per folder; `mapDockerSocket: true` adds `-v /var/run/docker.sock:/var/run/docker.sock`.
6. A step that runs in a container starts each process with `docker exec -i --workdir <dir> --user <agent uid>:<agent gid> -e NAME … <container> <command>`, so files it writes in the work folder belong to the agent's account.
7. At the end of the job, also after a cancel, a timeout or a failed `Initialize containers`: `docker rm -f` of the containers labeled with the install id and the dispatch id, then `docker network rm` of the network. When `minzo-client run` starts, and when each job starts, a Linux agent removes every container and network labeled with its install id: what a job left when the agent stopped or when that removal failed. A Docker daemon the agent cannot reach is skipped without a warning.

The folders are mounted at their own paths, so `Pipeline.Workspace`, `Build.SourcesDirectory`, `Agent.TempDirectory`, `Agent.ToolsDirectory` and every other folder variable mean the same path in a container and on the host. A value never reaches `docker`'s arguments: each `-e NAME` takes its value from the environment the agent gives the `docker` CLI, so a secret is never in a process list. A name that starts with `DOCKER_`, such as a `DOCKER_HOST` for a Docker-in-Docker service, would change the agent's own `docker` CLI there, so it goes into a `--env-file` of mode 0600 in `Agent.TempDirectory`, which the agent deletes when the `docker` command ends; such a value cannot hold a line break. A container step's environment is the step's `env:` and the variables the agent maps for a host step ([variables.md](variables.md#environment-variable-mapping)), without the agent's own environment; `PATH` is the image's, with the folders earlier steps prepended. `HOME` is `<Agent.TempDirectory>/home`, which the agent creates in `Initialize containers` and which the job's end empties with the temp folder. The agent's uid has no home and no user name in the image, so a tool that looks up its user, such as `ssh`, may print "No user exists for uid" (TD-225). With `mountReadOnly.work: true`, `HOME` is read-only too. `-e` and the env of a container resource set the container's environment when it is created.

Where each step runs, unless its `target` says otherwise:

| Runs | Steps |
|---|---|
| In the container | Script steps (`script`, `bash`, `pwsh`, `powershell`, `PythonRun@1`) and every other task that starts a process: the CLI tasks (`GoCli@1`, `NpmCli@1`, `Docker@1`, `KubectlRun@1`, …) and the `process`, `node` and `pwsh` handlers of plugin tasks. The agent looks a tool up on the container's `PATH` (`sh -c 'command -v <tool>'`), not its own. A tool an installer task put in the tool cache runs from the same path in the container, if the image's C library suits it. The feed tasks (`MavenFeedAuth@1`, `GradleFeedAuth@1`, `NpmFeedAuth@1`) write the user files under the step's `HOME`, which the container sees |
| On the host | `checkout`; `SshKeySetup@1`, which changes the agent account's `~/.ssh`; the built-in installer tasks (`InstallNode@1`, `InstallPython@1`, `InstallRuby@1` and every other `Install…@1` task), because they write the tool cache, which a container mounts read-only by default; and the tasks that run inside the agent and start no process: `FileCopy@1`, `FileDelete@1`, `FileArchive@1`, `FileExtract@1`, `ConfigTransform@1`, `ArtifactPublish@1`, `ArtifactDownload@1`, `PipelineCache@1`, `SecureFileDownload@1`, `HttpRequest@1` and the other in-process tasks. They read and write the same-path files the container sees |

`Docker@1` and `ComposeServices@1` in a container need the `docker` CLI in the image and `mapDockerSocket: true`; give them `target: host` to use the agent's own Docker instead.

Stopping a step that runs in a container ends its `docker exec` client; a process it started inside the container may run on until the job's end removes the container (TD-224).

`mapDockerSocket`, `options` and `volumes` give the container control of the host's Docker daemon or of host folders, which equals root on the host. Avoid them on shared agents. See [security.md](security.md#pipeline-code-on-the-agent).

## Externals

**Git on Windows is built in.** The Windows binary embeds MinGit (git-for-windows), downloaded and verified against its sha256 by `build-agents.sh` at build time and linked in with `//go:embed` on a `-tags mingit` build. At startup, when the host has no `git` on `PATH`, the agent unpacks the bundled git once under `<work>/_externals/mingit-<version>` (reused after, keyed by version) and prepends only its `cmd` folder to `PATH`, so checkout and the `git` capability work with no Git install and no network. A `git` already on `PATH` wins, and only `cmd` is added, so MinGit's own bash does not become the agent's `bash` capability. The Linux binary embeds nothing and uses the distribution's git.

No other externals ship this way yet (TD-101). Plugin tasks do not use externals: the `node` handler takes a Node.js 24 verified from the upstream mirror, from the tool cache or downloaded there ([plugin-sdk.md](plugin-sdk.md#execution-handlers)).

A server-hosted externals mirror stays a later design (post-v1): `GET /api/agent/v1/externals/{name}`, served from `MZ_EXTERNALS_DIR`, would let agents fetch other tools without internet. See [configuration.md](configuration.md).

## Re-registration and secret rotation

Running `configure` again with the **same name** in the same pool (ignoring case) re-registers that agent. The registration token must allow the pool and every environment requested.

- The agent keeps its id and its history. It gets a new key, and the old one stops working at once.
- Its environment memberships become the ones requested. Pass the same `--environment` and `--tags` again, or it leaves its environments and loses its tags.
- Its reported capabilities are replaced; user capabilities set by an admin are kept.
- A dispatch it was running fails with `AgentLost`, because the old process can no longer complete it.
- It shows offline until its next heartbeat.
- It is never enabled by a re-registration: an agent an admin disabled stays disabled. A `startDisabled` token disables it.
- It spends one token use, and writes an `agent.reregister` audit row with the token's id and name and the client address.
- With a token marked [**Only its own agents**](#tokens-for-an-autoscaler), only an agent that token registered can be re-registered. A token without the mark re-registers any agent in its pools, including one such a token registered.

```bash
sudo systemctl stop minzo
sudo minzo-client configure --url https://ci.example.internal --token mz_NEW \
  --pool linux-docker-prod --name orders-03 \
  --environment production --tags docker,orders --work /var/lib/minzo
sudo systemctl start minzo
```

```powershell
Stop-Service minzo
& 'C:\Program Files\Minzo\minzo-client.exe' configure --url https://ci.example.internal --token 'mz_NEW' `
    --pool windows-iis-prod --name web-01 --environment production --tags 'iis,web' --work 'D:\ci\_work'
Start-Service minzo
```

Full procedure: [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md).

If an agent's key may have leaked, first disable the agent (`PATCH /api/agents/{id}` with `{"enabled": false}`), then rotate it. The agent stays disabled after the rotation until an admin enables it. Or delete the agent and register a new one.

## Troubleshooting

| Symptom | Likely cause | Fix |
|---|---|---|
| `configure` fails with `401 unauthorized` | Token mistyped, expired, revoked, `maxUses` reached, or rotated since the value was copied | Extend an expired token, or create a new one, and check `expiresAt`, `uses` and `revokedAt` with `GET /api/regtokens`. After a rotation, put the current value in the autoscaler's secret store; rotate again if the value was lost before it got there |
| `configure` fails with `401 unauthorized`, and the server logs `agent registration refused` with the agent's name and pool | The token is marked **Only its own agents** and the name exists in the pool under another token, for example a hostname the cloud provider recycled | Delete that agent with `DELETE /api/agents/{id}`, or configure each VM with a unique `--name` |
| `configure` fails with `403 forbidden` | Pool or environment not in the token's scope | Use a token scoped to that pool and environment |
| `configure` fails with `404 not_found` | The pool does not exist and the token has no `autoCreate`, or the environment does not exist | Create it with `POST /api/pools` or `POST /api/environments` |
| `configure` fails with `400` "qualify it as project/name" | The bare `--environment` name matches several of the token's environments | Pass `--environment project/environment` |
| `configure` fails with `409 conflict` | The environment already has a resource with this name, from an agent in another pool | Choose another `--name`, or remove the old resource |
| `configure` fails with `400` "cannot be a tag" | A tag is `none`, starts with `!` or contains `$(`, which deployments use to select agents | Choose another tag name |
| `configure` refuses the URL | `http://` URL; TLS is required | Use `https://`. `--insecure-dev` is for development only |
| `configure` says it cannot write the config folder | Not run as root or Administrator | Run it as root, or from an elevated PowerShell |
| Agent registered, never runs jobs | Token holds new agents until enabled, or an admin disabled it | Enable the agent in **Pools and agents** or with `PATCH /api/agents/{id}` |
| Agent registered, stays `offline` | The service was not started, so no heartbeat was sent | `systemctl enable --now minzo` / `Start-Service minzo` |
| Agent online, jobs stay queued | Demands not met, wrong pool, or agent busy | Compare job demands with the agent's capabilities; add `--capability`, a user capability, or install the tool |
| Agent shows `offline` | Service stopped, host down, or no outbound HTTPS | `systemctl status minzo` / `Get-Service minzo`; check the firewall and proxy to the server URL |
| `minzo-client run` exits with code 3, logging that the server refused its credential, or stays offline after logging `agent token request answered 401 Unauthorized` | The agent was deleted, or re-registered by another `configure` with the same name | Re-run `configure` on this host with a valid token |
| Many agents offline at once | Network partition between agents and the server, or a long outage | The watchdog waits one heartbeat timeout after its own gaps; a partition it cannot tell apart (TD-40) |
| Deployment fails with `target offline: web-04` | An enabled target agent is not online | Bring it online, take it out of the target set, or set `offlineTargets: skip` to deploy to the rest. See [deployment-strategies.md](deployment-strategies.md#2-target-selection) |
| Dispatch failed with `AgentLost` | No heartbeat for 45 s during a job, or the agent was deleted or re-registered | [runbooks/agent-lost-during-deployment.md](runbooks/agent-lost-during-deployment.md) |
| Step fails with `the task <name>@<version> is not available on this agent` | The agent has no runner for the task, or the step runs a plugin task and the agent was built before plugin tasks | Upgrade the agent, or use a script step ([tasks/README.md](tasks/README.md)) |
| Checkout fails with `checkout needs git 2.31 or later` | Old git on the agent | Install a newer git; a sparse checkout needs 2.35 |
| Dispatch failed with `the agent stopped before the job finished` | The agent was stopped or restarted during the job | Expected after a service stop; re-run the job |
| Job warning `N log lines were not uploaded` | The server could not be reached before the report deadline | Check the agent's connection to the server; the step results are still recorded |
| Artifact upload or download hangs | Agent cannot reach the object-storage endpoint | Allow outbound HTTPS to the `MZ_S3_ENDPOINT` host |
| Artifact download fails sha256 verification | Object changed or damaged in storage | Do not bypass. Investigate the bucket (versioning, object lock) |
| Checkout fails with `401` / `403` from the git proxy | Job token expired, or the SHA is not pinned in the run | Check the job timeout. Only SHAs pinned at compile time can be fetched |
| `BashScript@1` never runs on a Windows agent | Missing `bash` capability: Git for Windows is not installed | Install Git for Windows and restart the agent, or put a `bash.exe` on `PATH`. WSL bash is not used |
| `PythonRun@1` fails with `No interpreter found` | No `python` on `PATH` | Install `python-is-python3` on Debian and Ubuntu, or set `pythonInterpreter` |
| A container job stays queued | No agent of the pool reports the `containerJobs` capability: none runs Linux with the docker CLI on its `PATH`, or each was built before container jobs | Install Docker on a Linux agent of the pool, or update the agent, and restart it |
| `Initialize containers` fails with `the agent has no install id` | The agent could not write `<work>/.install-id` at its start (an install configured before container jobs) | Make the work folder writable for the agent's account, or run `configure` again, and restart the agent |
| `Initialize containers` fails at `docker pull` with an access error | The image needs a login and the container resource has no `endpoint`, or the run comes from a fork, which receives no connections | Set `endpoint` to a `registry` connection; a fork run cannot pull such an image |
| A container step fails with `bash is not on the PATH of the container` | The job image has no bash | Use an image with bash, or `target: host` for the step |

## Open items

Milestone M5 settled the hold-until-enabled flag (`startDisabled`), the re-registration rule, the default `--name` and `--work`, the service accounts, drain (disabling an agent), empty token scopes and an absent `maxUses`, the system capability list and the precedence of capabilities. See ADR 0013.

- **TBD:** the agent's own log file. It logs to standard error, or to the Event Log as a Windows service.
- **TBD:** demand operators beyond `-equals`.
- **TBD:** joining several environments from the command line (the register API takes a list), and creating an environment at registration.
- **TBD:** ARM64 agent builds and their downloads.
- Settled after v1 (2026-10-29), with container jobs: Linux only, by the demand `containerJobs`; the agent's folders mounted at their own paths; `mapDockerSocket` off by default; values passed to `docker` by name ([Container jobs](#container-jobs), ADR 0030).
- Settled in M15, revised after v1: the Windows binary now embeds MinGit, so a Windows agent runs checkout with no Git for Windows install ([Externals](#externals), TD-101); Git for Windows is still needed only for `BashScript@1`. Dashboard self-update and checksums were added after v1 (ADR 0034).
- Settled in M8: the temp, tools and spool folders ([Workspace layout](#workspace-layout)); steps run as the agent's service account ([security.md](security.md#pipeline-code-on-the-agent)); the stop grace, the report deadline and the requeue cap.
- Known limits: TD-05 (Node runtime must track a supported LTS line), TD-13 (no automated Windows end-to-end run, elevated `configure` and the service mode included), TD-19 (one job per agent), TD-38 (claims read 100 candidates), TD-39 (a dispatch wakes every poll of its pool), TD-40 (a fleet-wide partition marks every agent offline), TD-54 (no submodules), TD-55 (a process that leaves its process group escapes the kill on Linux), TD-210 (the macOS LaunchAgent restarts after a refused credential), TD-212 (macOS support never run on a real Mac), TD-223 (no containers in a deployment to VM or pool resources), TD-224 (a stopped container step's process runs until the job ends), TD-225 (the agent's user has no name in a container image). TD-01 (watchdog grace), TD-16 (agent self-update) and TD-37 (placeholder runner) are resolved.
