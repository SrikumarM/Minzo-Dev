# ADR 0023: The end-to-end scenario runs on real containers with a Go driver, route and environment-variable docs are tested against the code, and one listen loop serves the scheduler and the dispatcher

> Status: Accepted for milestone M15. Builds on [ADR 0006](0006-scheduler-leader-skip-locked.md) (leader term), [ADR 0013](0013-agent-registration-claims-and-liveness.md) (wake-up hub, registration, liveness), [ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md) (mirrors, git proxy, webhooks), [ADR 0015](0015-scheduler-reconcile-deployments-and-status-outbox.md) (reconcile loop, rolling halt) and [ADR 0021](0021-web-ui-spa-embed-and-live-logs.md) (the `MZ_WEB_E2E` harness pattern).

This record explains how `test/e2e/run.sh` proves the roadmap's end-to-end scenario on the shipped server image and the real agent binary, how two tests keep the documented routes and environment variables equal to the code, and how the scheduler's `mz_run` listener and the dispatcher's `mz_dispatch` listener come to share one loop. It is for anyone changing the harness, the route tables, the server or agent settings, or either listener. The product rules are in the plan ([2026-10-23-2016](../plans/2026-10-23-2016-feat-v1-signoff-examples-docs-e2e-plan.md)). The other M15 fixes (the server HttpRequest cap and requeue, cache misses and deadlines, the log viewer's stop, the name-first secure-file ref, the Windows test skips) are local changes recorded in the plan and in the task pages, not here.

**Status:** Accepted (2026-10-23)

## Context

- Every milestone so far proved itself with in-process acceptance tests (`internal/server/cli/*_e2e_test.go`). None ran the image built from `deploy/server.Dockerfile`, the real `minzo-client` binary, the object store and a git host in separate containers. The M15 acceptance line is the roadmap's nine-step scenario.
- The host has bash and Docker, not Go or Node. Go runs only through `scripts/dev.sh` in `golang:1.27`, which streams the tree in with tar because Docker Desktop may not share the repository drive; `MZ_DEV_ARGS` adds `docker run` arguments. `TestWebHarness` already runs only with `MZ_WEB_E2E=1`.
- The server image's final stage is `debian:trixie-slim` with git, and it holds the Linux agent at `/usr/share/minzo/agents/minzo-client-linux-amd64`.
- Connections must be `https` (`gitprovider.CheckConnectionURL`). The server's mirrors run Debian git, which ignores `SSL_CERT_FILE` and gets no `GIT_*` from `Mirrors.env`, so a private git host's CA must be in the system bundle (M8 Windows run notes). A `generic-git` webhook is an HMAC-SHA256 of the body in `X-Signature-256`.
- The scenario kills an agent's container while its step runs, at a moment only the scenario code knows. The watchdog runs every 15 s; `MZ_HEARTBEAT_TIMEOUT` defaults to 45 s and accepts 15 s at least.
- The docs were written ahead of the code (TD-12). Routes live in `(*Server).table()`, `(*Server).agentTable()`, the hook route in `newServer`, and `gitproxy.Pattern` and `GET /download/{name}` in `cli/serve.go`. `docs/api/rest.md` writes them as `### METHOD /path` headings and table cells; `docs/api/agent-protocol.md` writes them relative to `protocol.BasePath`. Server and agent settings are `getenv("MZ_…")` literals; `docs/configuration.md` lists them in tables, and two rows (`MZ_EXTERNALS_DIR`, `MZ_ALLOW_REMOTE_LOGIN_TASKS`) name variables no code reads.
- `scheduler/listen.go` and `dispatcher/hub.go` hold the same listen, ping and reconnect loop twice; only the channel, the log text, the reconnect action and the payload handling differ.

## Decision

**Harness shape**

- `test/e2e/run.sh` owns infrastructure; a Go driver owns the scenario. run.sh builds `pipelines-e2e-server:local` from `deploy/server.Dockerfile`, creates network `pipelines-e2e`, starts PostgreSQL 16 and SeaweedFS on tmpfs, the git host and the server, bootstraps the admin, runs the driver, keeps logs on failure and tears everything down on `EXIT`, `INT` and `TERM`.
- The driver is `TestScenario` in package `test/e2e`. It skips unless `MZ_E2E=1`, so `make test` compiles it and never runs it. run.sh starts it through `scripts/dev.sh` with `MZ_DEV_ARGS` naming the container, the network, the one-time admin password and the Docker socket. Go is built only there and inside the image build.
- The driver makes every API call, git push and webhook, and creates, kills and restarts the agent containers through the Docker Engine API on the mounted socket, with `net/http` over a unix socket. The kill lands while agent 1's step prints its hold line.
- Seven sequential subtests (`1-setup` to `7-secret`) follow the plan's run order. The first failure ends the test, and run.sh prints the first failed subtest name as the failed step.
- Every container, including the driver container and the driver's agents, carries `--label pipelines-e2e=1` and a `pipelines-e2e-` name, and so does the network. run.sh removes by label at start and at exit, the driver container by its exact name once its label is confirmed, and the image tag; it never prunes and creates no named volume. Scratch files, the CA bundle and logs live in `bin/e2e/`.
- The driver reaches the Engine API through one helper that refuses any container name not starting with `pipelines-e2e-agent-` and any container without the label, and always creates with the label and the `pipelines-e2e` network. `TestDockerGuard` checks those rules in `make test` without Docker.
- Before it starts, run.sh records the id, name and state of every container without the label, leaving out containers started with `--rm`, which remove themselves whenever they end. After teardown it fails with `e2e: SAFETY: <name> was removed or stopped` when a recorded container no longer exists, or was running and no longer is.
- scripts/dev.sh joins the test database's network `pipelines-dev` only when `MZ_DEV_ARGS` names no network, so the driver container is on `pipelines-e2e` alone.

**Agents, git host and webhooks**

- Agent containers run the server image with the entrypoint replaced: git, bash and the agent binary of the same version are already there. Each runs `minzo-client configure` once (registration token, pool `linux-docker-builds`, environment `production`, tags `docker,orders`), then `minzo-client run`. State stays in the container layer under `/tmp/agent`, so a killed container restarts as the same agent. No Dockerfile is added under `deploy/` or `test/e2e/`.
- The git host is `test/e2e/githost/main.go`, the M8 fixture moved into the repo: `git http-backend` over `net/http/cgi` with a CA generated in Go. It serves TLS on `:443` for the server and plain http on `:80` for the driver's pushes and `/ca.pem`. run.sh appends the CA to the server's system bundle before the server starts.
- The driver sends each webhook itself, right after the push it means to trigger, signed with the secret it set on the connection. Pushes that must not trigger send none. The connection's `triggerMode` is `webhook`, so no poll starts a run behind the driver.
- The e2e server runs with `MZ_HEARTBEAT_TIMEOUT=25s`. Agents heartbeat every 10 s, so 15 s would leave a busy Docker Desktop VM 5 s before a live agent is failed with `AgentLost`; at 25 s a killed agent still turns into `AgentLost` within 25 + 15 s (the watchdog period), inside the scenario's 60 s.
- The secret check reads `runs.plan`, `timeline` and `log_lines` over SQL as well as the log API, because it checks the stored rows themselves, not only what the API shows.

**Docs drift tests**

- `TestRoutesDocumented` in `internal/server/api` builds an `http.ServeMux` from the code's patterns: `table()` and `agentTable()` on a zero `Server`, the hook route, `gitproxy.Pattern`, and `GET /download/{name}` as a literal naming `serve.go`. It extracts every `METHOD /path` mention from `rest.md` and `agent-protocol.md`, prefixes `protocol.BasePath` to agent-relative paths, and resolves each with `mux.Handler`. Every mention must resolve, and every pattern must be resolved by some mention. Paths with `*` or `…` name a family and are skipped, and so are lines that say `post-v1`.
- `TestEnvironmentVariablesDocumented` in `internal/server/config` collects `"MZ_…"` literals from non-test Go files under `cmd/` and `internal/`, skipping helper packages whose names end in `test`. It requires that set to equal the variables in the table rows of `docs/configuration.md`. `MZ_AGENT_CONFIG_DIR` gets a row in a new Agent table. `MZ_EXTERNALS_DIR` and `MZ_ALLOW_REMOTE_LOGIN_TASKS` leave the table for post-v1 prose. Externals become TD-101.
- Prose gets one careful read in M15 and no test.

**One listen loop**

- `store.Listener{Channel, Name, Connect, Quiet, Log, Connected, Notify}` with `Run(ctx)` holds the loop once. It does what both copies do today: `LISTEN` on its own connection; after each (re)connect, reset the back-off and call `Connected`; wait up to `Quiet` (5 s) for a notification and pass its payload to `Notify`; on a quiet spell, ping with a 3 s deadline; on any failure, reconnect after 1 s doubling to 30 s. The log line stays `"<Name> lost its database connection; reconnecting"`.
- `Hub.Run(ctx, connect)` keeps its signature and passes `WakeAll` and a pool-id parser. `Scheduler.listen` passes a connect from its pool's config, `notify(0, true)` for the full sweep, and a run-id parser. Payload parsing stays with each caller, so the loop knows no channel.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Assertions in shell over curl | Medium | Needs `jq` or fragile parsing on the host, and gives no clear failed step. |
| Another in-process acceptance test | Low | Exercises neither the image, the binary nor the network, which is the point of M15. |
| A compose file for the e2e stack | Medium | The agents must be killed and restarted mid-step by the scenario code anyway, and run.sh needs label-based teardown that compose does not give for driver-made containers. |
| run.sh kills agent 1 when the driver's log prints a marker | Medium | Couples two processes through log text and races the step. |
| A step that kills its own agent | Low | PID 1 ignores signals sent from inside its container, and it would not be a real container loss. |
| A test-only agent Dockerfile under `test/e2e/` | Low | The server image already has git, bash and the same-version agent. |
| A `post-receive` hook in the git host sends the webhook | Medium | Needs the secret and an HMAC tool in the git host, and the driver loses control of which push triggers. The server path is the same either way. |
| The default 45 s heartbeat timeout in e2e | Low | Kill-to-`AgentLost` can reach 60 s exactly, R11's bound. |
| The minimum 15 s heartbeat timeout in e2e | Low | Leaves 5 s over the 10 s heartbeat, so a loaded VM can fail a live agent with `AgentLost`. |
| Route test that parses Go source | Medium | Misses composed patterns such as `p + "/register"`. |
| A hand-kept route index in the docs | Low | A third list that can drift. |
| Exact string comparison of documented paths | Low | Fails on concrete examples (`/api/runs/9`) and on wildcard names; `ServeMux` matching handles both. |
| Tests for prose or YAML fragments in docs | High | No contract to check mechanically; the plan scopes golden Plans to `examples/` only. |
| Keep two listen loops | Low | The duplicate was flagged at M7 for sign-off; a fix to one would miss the other. |
| One shared connection listening on both channels | Medium | Ties the leader-only scheduler listener to the every-replica hub and changes reconnect behaviour; the plan requires no behaviour change. |

## Consequences

**Positive**

- One command proves the shipped image, the real agent binary, the store, a git host and the network through the whole roadmap scenario, and names the step that broke.
- Two repeated runs leave no container, network or volume; a crashed driver's agents are still removed by label.
- Adding a route or a setting without its docs, or documenting one the code lacks, fails `make test`.
- The listen loop's back-off, ping and resweep rules live in one place, tested through both callers.

**Negative**

- The driver container controls the host's Docker daemon through the socket. Accepted for a local harness that is removed at exit.
- The e2e agents run on Debian slim with the server's image, not on a build host image; enough because the fixture scripts need bash only.
- The webhook comes from the driver, not from a hook in the git host.
- The scenario's `AgentLost` timing is checked at `MZ_HEARTBEAT_TIMEOUT=25s`, not at the default; the default is covered by watchdog unit tests.
- The safety check cannot see a `--rm` container of another session that the harness stopped; the guard and the label-only sweeps are what keep the harness off those.
- A full run costs an image build; the first build on a new host can take several minutes.
- The route test keeps `GET /download/{name}` as a literal, because the test cannot import `cli`.

## Revisit when

- A Windows end-to-end runner exists (TD-13): add a Windows agent to the scenario and run the roadmap's Windows check there.
- The scenario nears its 15-minute budget: prebuild the image once per session or start agents during the build.
- Docs gain a third contract list that integrators depend on, such as metrics names or `##mz` commands: give it the same both-directions test.
- A third `LISTEN` channel appears: it uses `store.Listener`. If replicas start running many listeners, consider one connection per replica for all channels.
