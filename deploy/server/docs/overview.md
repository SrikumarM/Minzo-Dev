# Overview

Why Minzo Dev exists, what it is made of, and how a push becomes running jobs.

## Problem: "No hosted parallelism has been purchased or granted"

Hosted CI services sell concurrency as **parallel jobs**. A free tier may give you one job at a
time, a monthly cap on build minutes, or nothing until a grant is approved. A run then queues
behind the last one, or fails with an error such as:

> No hosted parallelism has been purchased or granted.

On some services your own self-hosted agents also count against a parallel-job quota, so adding
machines does not add concurrency by itself.

Minzo Dev has no such meter. It is open source and runs entirely on infrastructure you control.
Concurrency is the number of agents you run, and a `matrix` or `parallel` job fans out across all
of them.

## What it is

| Part | What it does |
|---|---|
| `minzo-server` (Go) | Receives git webhooks, compiles YAML pipelines, enforces access control and approval gates, schedules work, stores state in PostgreSQL and artifacts in S3-compatible storage. Serves the web UI. |
| `minzo-client` (Go) | Runs on build machines and deployment targets (Linux, Windows and macOS). Pulls jobs from the server over outbound HTTPS, runs the steps, streams logs back. |
| `minzo-migrate` (Go) | One-time converter for existing pipeline YAML. See [migration/README.md](migration/README.md). |

The binaries are `minzo-server`, `minzo-client` and `minzo-migrate`; the Go module path is
`minzo.dev/minzo`.

## Why

| Problem | How the platform addresses it |
|---|---|
| Hosted CI meters parallel jobs, so builds queue behind each other. | Concurrency is the number of agents you run. No license or quota limits it. |
| Deploy tools that push into servers need stored SSH keys or WinRM passwords. | Agents **pull** work over outbound HTTPS. Targets open no inbound ports, and the server stores no login for them. |
| Pipeline logic copied into every app repo drifts. | App repos stay thin and use `extends` on a central template repo through `resources.repositories`, pinned to a tag or SHA. Scripts (`.ps1`/`.sh`) live in git. |
| A YAML edit can remove a production gate. | Approvals, branch control, required templates and locks are configured on the **environment**, never in YAML. |
| Fleet deploys break everything at once. | `rolling` deployments with `maxParallel` as a count or a percentage. Rolling halts on the first failed batch and runs the `on.failure` rollback hook. |
| Rebuilding to roll back gives a different binary. | Artifacts are immutable. Rerunning the deploy stage of a historic run never rebuilds; it deploys the stored package. |

## How it works

### From push to running jobs

1. **Trigger.** A git push or pull request fires a webhook, or the server polls the git host. A
   schedule or another pipeline finishing can start a run too.
2. **Compile.** The server reads `pipeline.yml` and its templates, pinned to a tag or SHA, and
   compiles them into a resolved plan. Errors stop the run before any agent is used.
3. **Schedule.** Each job becomes one **dispatch**. A matrix leg and a `parallel` slot each get
   their own dispatch. A dispatch is queued as soon as the jobs it depends on finish.
4. **Claim.** Every agent long-polls the server and claims one dispatch at a time from its pool,
   when its capabilities meet the job's `demands`. The server allows one running dispatch per agent.
5. **Run.** The agent checks out the pinned commit through the server's job-token git proxy, runs
   the steps, and streams masked logs back. A heartbeat watchdog fails the jobs of an agent that
   goes silent.
6. **Publish and deploy.** Artifacts go to the object store once and are never rewritten.
   Deployment jobs roll out in batches to the environment's targets, behind its approval and lock
   checks.

### How many jobs run at once

- **Across the server:** no fixed limit. The count is the number of online agents that are free and
  match.
- **Per job:** `strategy.maxParallel` caps how many matrix legs or parallel slots run at the same
  time. `strategy.rolling.maxParallel` sets a deployment's batch size, as a count or a percentage.
- **Per machine:** one agent runs one job, but one host can hold several agents. Each lives in its
  own folder with its own service, named `minzo.<pool>.<name>` (a branded binary uses its own name
  in place of `minzo`).
- **When a job waits:** the run page says why. Examples: no agent of the pool is online, all of
  them are busy (and with which pipeline), no idle agent meets the job's demands, or some number
  of jobs are ahead in the queue.
