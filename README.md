<p align="center">
  <img src="docs/assets/logo.svg" width="72" alt="Minzo Dev logo">
</p>

<h1 align="center">Minzo Dev</h1>

<p align="center">
  <strong>Self-hosted CI/CD for YAML pipelines.</strong><br>
  Jobs run on your own machines, as many at once as you have agents, with no parallel-job fee and no inbound ports.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" alt="License: Apache-2.0"></a>
  <a href="deploy/server/go.mod"><img src="https://img.shields.io/badge/go-1.27-00ADD8.svg?logo=go&logoColor=white" alt="Go 1.27"></a>
  <a href="docs/agents.md"><img src="https://img.shields.io/badge/agents-Linux%20%7C%20Windows%20%7C%20macOS-4b5ba6.svg" alt="Agents: Linux, Windows, macOS"></a>
  <a href="deploy/server/docker-compose.yml"><img src="https://img.shields.io/badge/server-Docker%20Compose-2496ED.svg?logo=docker&logoColor=white" alt="Server: Docker Compose"></a>
  <a href="https://srikumarm.github.io/Minzo-Dev/"><img src="https://img.shields.io/badge/docs-site-1b2a4a.svg" alt="Documentation site"></a>
</p>

<p align="center">
  <a href="https://srikumarm.github.io/Minzo-Dev/">Documentation</a> ·
  <a href="docs/getting-started.md">Getting started</a> ·
  <a href="docs/yaml-reference.md">YAML reference</a> ·
  <a href="docs/api/rest.md">REST API</a> ·
  <a href="docs/security.md">Security</a>
</p>

---

## Why Minzo Dev

- **No concurrency meter.** Concurrency is the number of agents you run. Ten agents run ten jobs.
- **Pull agents, closed targets.** Agents reach the server over outbound HTTPS. Deployment targets
  open no inbound port, and the server stores no login for them.
- **Gates a YAML edit cannot remove.** Approvals, branch control and locks live on environments and
  secure files, not in the pipeline file.
- **Safe rollouts.** Rolling deployments halt on the first failed batch and run the rollback hook.
  Artifacts are immutable, so going back deploys the stored build, never a rebuild.
- **Your data stays with you.** Code, logs and secrets stay in your PostgreSQL and object store,
  encrypted with your own key.

Pipelines use the stage / job / step / deployment YAML style many teams already know, implemented
independently under vendor-neutral names ([trademarks](docs/TRADEMARKS.md)).

## Capabilities

| Area | What you get |
|---|---|
| Pipelines as code | Stages, jobs, deployment jobs, typed templates, `extends`, matrix and parallel jobs, three expression syntaxes, and an editor with completion, validation and a graph view |
| Agents and pools | Linux, Windows and macOS agents, several per host, selected by pool, demands and tags; pools limited to the projects that may use them |
| Deployments | Environments with approval, branch control, required template and lock checks; `runOnce` and `rolling` strategies with lifecycle hooks |
| Library | Variable groups, and secure files with pipeline permissions, approvals and branch control |
| Tasks | A catalogue of 161 tasks (91 running today) and a plugin SDK for Node, PowerShell or native tasks |
| Access | Roles from a fixed permission catalogue, global and per project; OpenID Connect and OAuth 2.0 sign-in; two-step sign-in |
| Operations | Encrypted scheduled database backups, retention, a hash-chained audit log, and notifications to email, chat apps and webhooks |
| Integration | Git hosts by webhook or polling, status checks, a REST API behind every screen, and an MCP endpoint for assistants |

The [Features](docs/features.md) page explains each one.

## Architecture

```mermaid
flowchart LR
  dev([git push]) --> host[Git host]
  host -- webhook --> api
  subgraph server[minzo-server]
    api[Webhook and API] --> compiler[Compiler] --> queue[(Job queue<br/>PostgreSQL)]
  end
  agents[minzo-client agents<br/>Linux, Windows, macOS] -- claim jobs over outbound HTTPS --> queue
  agents -- logs and status --> api
  agents -- artifacts --> s3[(S3-compatible<br/>object store)]
```

| Component | Role |
|---|---|
| `minzo-server` | Compiles pipelines, enforces access control and gates, schedules jobs, and serves the web UI |
| `minzo-client` | The agent: pulls jobs, runs the steps, streams logs back |
| `minzo-migrate` | Converts pipeline YAML from another service, once ([guide](docs/migration/README.md)) |

More in [Architecture](docs/architecture.md) and [How it works](docs/overview.md#how-it-works).

## Quick start

You need Docker with Compose v2 and a TLS certificate (`server.crt` and `server.key`) for the server.

```sh
git clone https://github.com/SrikumarM/Minzo-Dev.git minzo
cd minzo/deploy/server
mkdir -p tls                          # copy server.crt and server.key into it
MZ_S3_ENDPOINT=http://objects:8333 MZ_S3_PUBLIC_ENDPOINT=http://localhost:8333 MZ_S3_ACCESS_KEY=ci \
  ./setup.sh https://localhost:8443   # writes .env with random secrets, starts the stack
```

1. Open `https://localhost:8443/signup` and paste the setup token `setup.sh` printed to create the
   first administrator.
2. [Build and import the agent binaries](docs/development.md#build-and-release-the-agent), then create
   a registration token under **Tokens**.
3. Install an agent on a build machine with `install-agent.sh` or `install-agent.ps1`
   ([agents](docs/agents.md)).
4. Create a project, a git connection and a pipeline, then push a `pipeline.yml`:

```yaml
trigger: [ main ]
pool: linux-builds

jobs:
  - job: Test
    strategy:
      parallel: 4                     # four copies, each on its own free agent
    steps:
      - checkout: self
      - bash: ./run-tests.sh --shard $(System.JobPositionInPhase) --of $(System.TotalJobsInPhase)
```

The full walkthrough, with production settings, is in [Getting started](docs/getting-started.md).

## Documentation

The documentation is published as a [website](https://srikumarm.github.io/Minzo-Dev/) and is also
readable in [docs/](docs/). The task pages and pipeline references are served inside the app too,
under **Guide**.

| Topic | Start with |
|---|---|
| Install and operate | [Getting started](docs/getting-started.md), [Configuration](docs/configuration.md), [Agents and pools](docs/agents.md), [Backup and restore](docs/backup-and-restore.md), [Runbooks](docs/runbooks/approve-production-release.md) |
| Write pipelines | [YAML reference](docs/yaml-reference.md), [Expressions](docs/expressions.md), [Variables](docs/variables.md), [Tasks](docs/tasks/README.md), [Plugin SDK](docs/plugin-sdk.md) |
| Deploy | [Environments and approvals](docs/environments-and-approvals.md), [Deployment strategies](docs/deployment-strategies.md), [Artifacts and redeploy](docs/artifacts-and-redeploy.md) |
| Access and security | [Roles and permissions](docs/rbac.md), [Single sign-on](docs/sso.md), [Security](docs/security.md) |
| APIs | [REST API](docs/api/rest.md), [Agent protocol](docs/api/agent-protocol.md), [MCP endpoint](docs/api/mcp.md) |
| Questions | [FAQ and limitations](docs/faq.md) |

To build the site locally: `pip install -r tools/docs/requirements.txt && mkdocs serve`.

## Contributing

Issues and pull requests are welcome. Read [Development](docs/development.md) for the repository
layout, the test commands and the rules every change follows: the naming rules in
[TRADEMARKS.md](docs/TRADEMARKS.md), an SPDX header on every source file, and dependencies under
Apache-2.0, MIT, BSD or ISC licenses only.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
