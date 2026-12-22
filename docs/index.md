---
hide:
  - navigation
  - toc
---

# Minzo Dev

<p class="mz-lede">Self-hosted CI/CD for YAML pipelines. Jobs run on your own Linux, Windows and
macOS machines, as many at once as you have agents, with no per-parallel-job fee and no inbound
ports on your servers.</p>

[Get started](getting-started.md){ .md-button .md-button--primary }
[Pipeline YAML reference](yaml-reference.md){ .md-button }

## What you run

| Part | What it does |
|---|---|
| `minzo-server` | Receives git webhooks, compiles pipelines, enforces access control and approval gates, schedules jobs, and serves the web UI. State lives in PostgreSQL, artifacts in S3-compatible storage. |
| `minzo-client` | The agent, on build machines and deployment targets. It pulls jobs over outbound HTTPS, runs the steps and streams the logs back. |
| `minzo-migrate` | A one-time converter for pipeline YAML from another service ([Converting pipelines](migration/README.md)). |

## Find your way

<div class="grid cards" markdown>

-   :material-rocket-launch-outline: **Install and operate**

    ---

    Start the server with Docker Compose, add agents, connect git hosts, and back up the database.

    [Getting started](getting-started.md) · [Configuration](configuration.md) · [Agents and pools](agents.md)

-   :material-file-code-outline: **Write pipelines**

    ---

    Stages, jobs, steps and deployment jobs; templates, expressions, variables and 161 tasks.

    [YAML reference](yaml-reference.md) · [Expressions](expressions.md) · [Tasks](tasks/README.md)

-   :material-shield-check-outline: **Deploy safely**

    ---

    Approvals, branch control and locks on environments and secure files; rolling deployments that halt on failure.

    [Environments and approvals](environments-and-approvals.md) · [Deployment strategies](deployment-strategies.md)

-   :material-account-key-outline: **Govern access**

    ---

    Roles from a fixed permission catalogue, single sign-on, two-step sign-in and a hash-chained audit log.

    [Roles and permissions](rbac.md) · [Single sign-on](sso.md) · [Security](security.md)

-   :material-api: **Automate**

    ---

    Every screen has an API call. Agents speak a versioned protocol, and assistants connect over MCP.

    [REST API](api/rest.md) · [Agent protocol](api/agent-protocol.md) · [MCP endpoint](api/mcp.md)

-   :material-lifebuoy: **Get help**

    ---

    Answers to common questions, known limits, and step-by-step procedures for production work.

    [FAQ and limitations](faq.md) · [Runbooks](runbooks/approve-production-release.md)

</div>

## How it fits together

The agents pull work, so no job waits on a license slot: each free agent claims the next job it
can run.

```mermaid
flowchart LR
  dev([git push]) --> host[Git host<br/>GitHub, GitLab, generic git]
  host -- webhook --> api

  subgraph server[minzo-server]
    api[Webhook and API] --> compiler[Compiler<br/>pipeline.yml to plan]
    compiler --> queue[(Job queue<br/>PostgreSQL)]
  end

  a1[Agent 1<br/>Linux] -- claims a job<br/>outbound HTTPS --> queue
  a2[Agent 2<br/>Linux] -- claims a job --> queue
  a3[Agent 3<br/>Windows] -- claims a job --> queue
  a4[Agent N<br/>any OS] -- claims a job --> queue

  a1 & a2 & a3 & a4 -- logs and status --> api
  a1 & a2 & a3 & a4 -- artifacts --> s3[(S3-compatible<br/>object store)]
```

## Compared with hosted CI that meters parallel jobs

| | Hosted CI with metered parallel jobs | Minzo Dev |
|---|---|---|
| Cost of concurrency | Paid per parallel job, plus build minutes on hosted agents | No license fee. You pay only for the machines you run. |
| Concurrency limit | The parallel jobs your plan grants | The online agents that match a job's pool and demands |
| Where jobs run | Vendor-hosted VMs, or your agents counted against the quota | Your Linux, Windows and macOS machines, with several agents per host |
| Network | Agents call the vendor's service | Agents call your server over outbound HTTPS. Targets open no inbound port. |
| Code, logs and secrets | Stored with the vendor | Kept in your PostgreSQL and object store, encrypted with your own `MZ_MASTER_KEY` |
| Production gates | Varies | Approvals, branch control and locks live on the environment, not in YAML |

More in the [Overview](overview.md) and the [Features](features.md).
