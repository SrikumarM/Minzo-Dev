# ADR 0030: Container jobs run on Linux agents by demand, mount the agent's folders at their own paths, and pass every value to docker by name

> Status: Accepted. Builds on [ADR 0016](0016-agent-executor-spool-and-job-reports.md) (the executor), [ADR 0020](0020-tier1-tasks-connections-cache-and-server-http.md) (connections at claim, the job's docker config) and [ADR 0026](0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md) (standard records). It settles the container TBDs of [yaml-reference.md](../yaml-reference.md#container-resources), [agents.md](../agents.md#container-jobs) and [api/agent-protocol.md](../api/agent-protocol.md#containers).

**Status:** Accepted (2026-10-29)

This record answers the request to build container jobs after v1: `resources.containers`, a job's `container` and `services`, and a step's `target`, on Linux agents with Docker.

## Context

- v1 rejected the four keys with "not supported yet" and left open the Windows target, inline containers, the mount points, `mapDockerSocket`'s default and the shapes of the job message's `container` and `services`.
- The agent already runs `ContainerImage@1` with a docker config of the job's own under `Agent.TempDirectory`, without the host's logins ([ADR 0020](0020-tier1-tasks-connections-cache-and-server-http.md)).
- Every folder variable (`Pipeline.Workspace`, `Build.SourcesDirectory`, `Agent.TempDirectory`, the tool cache) is a host path, and many tasks run inside the agent against those paths.
- The server accepts timeline records for seq 0 to steps+1 only, keyed by the job message's step count.

## Decision

**Linux by demand.** The compiler adds the demand `containerJobs` to a container job's pool. Only an agent that runs container jobs reports that capability, on Linux with the docker CLI, so a Windows or macOS agent, or one built before container jobs, never claims one. A `pool: server` job with containers is a compile error, and so is a deployment to VM resources, whose targets the compiler cannot give the demand ([TD-223](../tech-debt.md#register)). Windows container jobs stay open item O6.

**Inline containers.** A job's `container` is a `resources.containers` alias, else an image reference, or a mapping with a container resource's keys except `container`. A step `target` is `host` or an alias; an alias other than the job container's starts like the job container. `checkout` has no `target` and runs on the host.

**Same-path mounts.** The agent mounts its work folder, `Agent.ToolsDirectory` and `_work/_tasks` into each job and target container at the paths they have on the host, with no translation. `mountReadOnly.work` defaults to `false`, `tools` and `tasks` to `true`; `externals` is accepted and does nothing, since the agent has no externals folder. Every variable therefore means the same path inside and outside, and the in-process tasks keep working on the host against the files a container step wrote.

**Lifecycle.** The scheduler puts an `Initialize containers` step first in a container job's message (`initContainers: true`); its record has kind `init`, so the server's seq bounds stay as they are and the UI shows it like Initialize job. In it the agent creates the network `mz_<install>_<dispatch>`, where `<install>` starts the agent install's random id, writes each `endpoint`'s login into the job's docker config, pulls each image, starts the services (`docker run -d --network-alias <name>`, waiting up to 5 minutes for a health check to report healthy), then creates and starts the job container (`--entrypoint tail <image> -f /dev/null`) and the targets. Every network and container is labeled `mz.agent=<install id>` and `mz.dispatch`; the install id, not the agent id, because agents of different servers may share a Docker daemon. The job's end removes the containers, then the network, by those labels, also after a cancel, a timeout or a failed init; at `minzo-client run` and at each job's start a Linux agent removes what is labeled with its install id.

**Running steps.** Every process a step starts runs through `docker exec -i --workdir <dir> --user <uid>:<gid> -e NAME … <container> <argv>`, except checkout's git, `SshKeySetup@1` and the built-in installer tasks, which change the host or the tool cache. Each value reaches the container through the `docker` CLI's own environment, `-e NAME` without `=value`, so no secret is in an argument; a `DOCKER_` name, which would steer the CLI itself, goes through a 0600 `--env-file` instead, and the agent's own `docker` CLI always keeps the agent's `DOCKER_*` values. A step's container environment is its mapped variables and `env:` on the image's `PATH`, with the folders earlier steps prepended, and `HOME` set to `<Agent.TempDirectory>/home`, since the agent's uid has no home or name in the image ([TD-225](../tech-debt.md#register)). Tool lookups run `sh -c 'command -v <tool>'` in the container.

**Connections.** An `endpoint` is checked at compile time like a `connection:registry` input and joins the dispatch's connection refs, so the claim delivers it as it does a step's; a fork run gets none, and a pull that needs a login fails.

**Options.** `options` is split like a task's `arguments`; `ports` and `volumes` pass through as `-p` and `-v`; `mapDockerSocket` defaults to `false`. The compiler refuses none of them: the pipeline author owns the agent, and [security.md](../security.md) says they are root-equivalent.

## Options considered

| Option | For | Against |
|---|---|---|
| Fixed mount points (`/__w`, `/__a/tasks`) with path translation | Images see short, stable paths | Every folder variable, every input that holds a path and every in-process task needs translating, both ways |
| **Same-path mounts** | Nothing to translate; host and container steps share files | Paths depend on the agent's `--work`; an agent in a container needs its work folder at the same path on the Docker host |
| Detect a Windows agent at claim | No demand in the Plan | The claim would need container knowledge; a demand already does it |
| **Demands on the pool** | Visible in the Plan; reuses matching | A pool without a Linux Docker agent queues the job |
| A standard record the agent adds with a new seq | No step in the message | The server's seq bounds and step count would change |
| **A server-added first step** | The bounds stay; an old agent fails it visibly | One more step in the message |
| Values in `-e NAME=value` | Simpler | Secrets in the process list |

## Consequences

- Script steps, CLI tasks and plugin handlers run in the image's tools; in-process tasks run on the host against the same files.
- Stopping a container step ends its `docker exec` client, not always its process ([TD-224](../tech-debt.md#register)).
- A tool cache built on a glibc host may not run in a musl image.

## Action items

1. [x] Schema and Plan: the four keys, inline containers, demands and errors.
2. [x] Job message: `container`, `services`, `targets`, step `target`, the Initialize containers step, endpoint connection refs.
3. [x] Agent: lifecycle, `docker exec` wrapping, in-container lookups, cleanup at job end and agent start.
4. [x] Docs: yaml-reference.md, agents.md, agent-protocol.md, configuration.md, security.md, variables.md.
