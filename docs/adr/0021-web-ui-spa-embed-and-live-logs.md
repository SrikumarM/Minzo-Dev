# ADR 0021: The web UI is a React SPA built with esbuild and embedded in the server, live logs stream over SSE from a per-stream database poll, and every other screen polls

> Status: implemented in milestone M14, with the refinements listed under "As built". Builds on [ADR 0012](0012-sessions-tokens-and-route-permissions.md) (sessions, route permissions), [ADR 0015](0015-scheduler-reconcile-deployments-and-status-outbox.md) (deployments, halt rule), [ADR 0016](0016-agent-executor-spool-and-job-reports.md) (log lines), [ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md) (artifacts, redeploy), [ADR 0018](0018-environment-checks-approvals-and-locks.md) (approvals, locks) and [ADR 0019](0019-secrets-variable-groups-and-secure-files.md) (masked text, secrets never returned).

This record explains how M14 builds the SPA and ships it inside `ci-server`, how the server serves and protects it, how a running dispatch's log reaches the browser, which API additions ship and how their shapes differ from docs/web-ui.md section 16, and how the browser tests run. It is for anyone changing `web/`, the `web` Go package, the logs route, the approvals decide path, the deployments query or the build scripts. The product rules are in the plan ([2026-10-23-0746](../plans/2026-10-23-0746-feat-web-ui-plan.md)); the screens are in [web-ui.md](../web-ui.md) and the routes in [api/rest.md](../api/rest.md).

**Status:** Accepted (2026-10-23); implemented in M14, with the refinements listed under "As built"; superseded in part by [ADR 0024](0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md) (toolchain, font, type)

## Context

- No `web/` folder exists. `make web` only prints that the UI arrives in M14. docs/architecture.md section 4 embeds the SPA with `go:embed` and limits Go dependencies; this milestone adds none.
- Agents send log batches about once a second through `AddLogLines`. `log_lines` is keyed by `(dispatch_id, step_seq, line_no)`, and only the paged log route reads it. ADR 0016 notes that live logs need a fan-out.
- A browser signs in with the `__Host-mz_session` cookie (HttpOnly, Secure, SameSite=Strict) and sends `X-Requested-With: minzo` on login and mutations (ADR 0012). Permissions are judged per project under the docs/rbac.md override rule.
- docs/web-ui.md section 16 leaves thirteen API additions (A1 to A13) and section 18 five open items to M14. The approve call checks eligibility inline in `decide()` (ADR 0018). A deployment job's environment lives only in the run's plan JSON. The halt rule already writes Skipped dispatch rows for later batches (ADR 0015).
- `serve.go` sets no `WriteTimeout`, because of the git proxy. The lint walk covers every folder except `.git` and `bin`; the licence lint reads Go modules only (TD-33).
- Allowed licences are Apache-2.0, MIT, BSD and ISC, for npm packages and fonts alike. Scale: about 500 agents, about 200 concurrent dispatches, N replicas with no stickiness.

## Decision

**Toolchain**

- The SPA lives in `web/` as plain JavaScript with JSX, built by one `esbuild.build` call in `build.mjs` into hashed files under `web/dist/assets`, plus `web/dist/index.html`. One bundle, no code splitting, `legalComments: 'none'` (licence text lives in `NOTICE`).
- Runtime dependencies are `react` and `react-dom` only; dev dependencies are `esbuild` and `@playwright/test`. Exact versions, with a lockfile. Router (history API), fetch wrapper and poll hook are house code under about 150 lines. No router, state, CSS or component library, and no TypeScript.
- Every install, build and browser test runs in pinned Docker images through `scripts/web.sh`: one Node tag, shared with `deploy/server.Dockerfile`, and a Playwright image whose tag equals the `@playwright/test` version. `web/` goes into the container as a tar without `node_modules` and `dist`, and only `dist/` comes back. Host Node is never used, and `node_modules` never exists in the working tree.
- `make web` calls `scripts/web.sh build`. The server Dockerfile gains a Node stage that builds the bundle and copies it into the Go stage, so a released image always carries the real UI.
- `internal/lint/npm_license_test.go` reads `web/package-lock.json`: every package's licence must be an allowed one, and every bundled (non-dev) package must be named in `NOTICE`. This resolves TD-33 with no network and no tool. Web sources carry the SPDX header; the lint walk skips `web/dist` as generated output.

**Embedding and serving**

- Package `web` embeds `all:dist` with `go:embed`. `web/dist/.gitkeep` is committed and the rest of `dist/` is ignored, so the pattern always matches and `go build`, `go vet` and `go test` need no Node step.
- `serve.go` registers `mux.Handle("/", web.Handler())` beside `"/api/"`. It is `"/"`, not `"GET /"`: Go's mux panics on `"GET /"` next to `"/api/"`. The handler answers `405` to methods other than GET and HEAD. `/download/` and the git proxy keep their more specific patterns.
- `/assets/<file>` is served from the embed with `Cache-Control: public, max-age=31536000, immutable`. A missing asset is `404`, never `index.html`.
- Any other path returns `index.html` with `Cache-Control: no-cache` and an `ETag` of its SHA-256, so deep links load and a new release is picked up on the next navigation.
- Without a built `index.html`, every page path returns a fixed placeholder that says the UI was not built and names `make web`.

**Security headers**

- `index.html`, the placeholder and assets carry `Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`, plus `X-Content-Type-Options: nosniff` and `Referrer-Policy: same-origin`. API JSON keeps `no-store` and gets no CSP.
- `index.html` has no inline script or style. Icons are inline SVG elements. Server text renders as React text children, never as HTML.
- The SPA authenticates only with the session cookie and sends `X-Requested-With: minzo` on every call. Browser storage holds only `ci.lastProject`, read and written inside try/catch.

**Live logs over SSE**

- `GET /api/dispatches/{id}/logs?stream=1` streams in the rest.md event format, now settled: `log` with id `<stepSeq>:<lineNo>`, `step`, and `end`. It keeps the route's permission and project check, so a missing session is a JSON `401` and an unreadable dispatch a JSON `404` before any stream byte.
- Each stream polls the database once a second: one query for the dispatch state and step records, then `store.LogPage` pages of 200 lines after the cursor. The state is read before the lines, so `end` is sent only after every stored line. No index and no channel are added, and `AddLogLines` is unchanged.
- The stream resumes after `Last-Event-ID`, or after `?after=<s:l>` for a new `EventSource`, which cannot set the header. The header wins; a malformed id is `400`. The resume key is the table's primary key, so any replica serves a reconnect with no repeat and no gap.
- The stream opens with `retry: 2000`, sends `: keepalive` after 15 s of silence, and sets a 10 s write deadline on each flush through `http.ResponseController`. It ends after 5 minutes, and the browser reconnects through the normal gates; this bounds how long a revoked session can read a log. It also ends on `Options.PollStop` at shutdown.
- Each replica allows 1,000 open streams; above that the answer is `503 unavailable`, and the SPA retries after 5 s with `?after=`. A stream holds no database connection between ticks.

**Polling elsewhere**

- Lists and the Dashboard poll every 15 s; the run page polls its timeline every 5 s until the run is final. `usePoll` schedules the next call only after the previous one settles. It stops while the tab is hidden and runs once when the tab is visible again. Open item 18.2 keeps its default: no SSE for the run page.

**Data**

- Migration `0010_web.sql` adds `runs_pipeline_id_idx ON runs (pipeline_id, id)`, the column `run_jobs.environment` with a backfill from `runs.plan` for deployment jobs, and two partial indexes: `run_jobs (environment, run_id) WHERE kind = 'deployment'` and `dispatches (environment_resource_id, id) WHERE hook = 'lifecycle' AND result = 'Succeeded'`. The scheduler passes each deployment job's environment to `CreateJobs`.

**API additions in v1**

- Run objects gain `project` (A4, project only). `GET /api/runs` lists runs newest first, with `project` required plus `pipelineId`, `limit` and `cursor`; items add `startedAt` and `finishedAt` and no stage summary (A3, reduced).
- Pipelines gain `lastRun`, and `?failing=true` returns the failing pipelines with `firstError`, `failureStreak` and `failingSince`, not paginated (A2). Redeploys, canceled runs and runs stopped by a check do not count; `SucceededWithIssues` passes (18.3).
- `GET /api/projects/{p}/pipelines/{id}/parameters?branch=` needs `runs.queue`, not `*.read`, because it may fetch from the git host. It answers `{branch, sha, parameters}`, with the queue path's `422` diagnostics (A5).
- Approval items, and the approve and reject answers, gain `canApprove` and `cannotApproveReason` (A8, fields only). Server-side filters do not ship.
- `GET /api/projects/{p}/deployments/current` answers `{environments, items[{pipelineId, pipeline, cells{<env>: {live, mixed}}}]}`, environments ordered by id (18.1). The server picks the live build and the mixed line with one pure function, `liveOf`; the SPA only renders (A11, reduced).
- `GET /api/tasks` lists the Tier 1 catalogue as `{name, versions, builtIn}` with no `id`, through a new `tasks.Catalog.List()`.
- docs/api/rest.md and docs/web-ui.md section 16 are updated to these shapes.

**Approval eligibility**

- One function, `eligibility(p, approval, rules, decided)`, returns `""` or the reason: `not_pending`, `no_permission`, `not_approver`, `requester`, `already_decided`, in the order `decide()` checks today. `decide()` calls it under the same locks and maps each reason to its current status and message, and the list sets `canApprove` from it. The field and the call cannot disagree.

**Design and type**

- The design plan comes before any markup, following the frontend-design process: a "Visual design" section in docs/web-ui.md with named colour tokens, type roles and scale, wireframes of the shell, Dashboard, Run page and Approvals inbox, and a review that names each generic default it revised. The project's own identity is the brand kit; no company brand applies.
- Type uses system font stacks only. Most common UI fonts ship under the SIL Open Font License, which is outside the allowed four, so no font file is embedded. The page loads nothing from another origin.

**Browser tests**

- `TestWebHarness` in `internal/server/cli` runs only with `MZ_WEB_E2E=1`. It starts `ci-server` in process on `:8080` from the working tree with the embedded bundle, on `pipelines-testdb` and `pipelines-tests3`, with in-process agents on the real agent protocol, a gittest host and seeded data. A control API on `:9000` offers `/seed`, `/agents/{n}/stop` and `/done`.
- Playwright runs in its own container with `--network container:pipelines-webe2e`, so it reaches the server on `http://localhost`, where Chromium accepts the `Secure` `__Host-` cookie. One server per run, one worker. `scripts/web.sh e2e` runs it all; `scripts/dev.sh` gains `MZ_DEV_ARGS`.
- The flows are the roadmap's UI checks plus one admin smoke flow over every navigation screen. Each flow fails on a console error, a page error or a Retry panel. Pure SPA logic has `node:test` self-checks that run before every build.

**Deferred**

- The plan's deferred items take TD-76 to TD-85, in the plan's order: runs list filters and the stage strip, `sourceMessage`, `waitedSeconds`, pipeline edit (A6), artifact download (A7), approval server filters and `GET /api/approvals/{id}`, the environment Deployments tab and list fields (A9, A10), the other deployed-where lines, a single-pipeline GET, and the `gitStatus` refresh after final.
- This design's shortcuts take TD-86 to TD-91: the per-stream database poll (TD-86), the per-replica stream cap with no per-user cap (TD-87), the full-history scan in `deployments/current` (TD-88), the cross-project walk in `GET /api/runs` without `pipelineId` (TD-89), the 10,000-line DOM cap in the log viewer (TD-90), and four queries per failing pipeline for `firstError` (TD-91).

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Vite | Medium | Adds a bundler, a dev server and a plugin chain that one esbuild call does not need. |
| TypeScript | Medium | esbuild only strips types; checking them needs `tsc`, a second toolchain. |
| Router, state, CSS or component libraries | Low | The house code is under 150 lines, and each library is a dependency to vet. |
| Node on the host | Low | Not reproducible, and `node_modules` in the tree would be walked by the brand lint. |
| Commit the built bundle | Low | Large diffs on every UI change, and the lints would scan vendor code. |
| Poll the paged log route every 2 s | Low | Three docs name SSE, and it is the only way to hold the 3 s live-log target. |
| LISTEN/NOTIFY fan-out per replica | Medium | A NOTIFY per log batch on the hottest write path, and lost notifications need the poll anyway (TD-86). |
| Re-check the session inside the stream loop | Low | The 5-minute lifetime reuses the gates and also rebalances streams across replicas. |
| A per-user stream cap | Low | No v1 flow needs it (TD-87). |
| A current-deployment table kept by the scheduler | Medium | A scheduler write-path change; one column and a grouped scan serve v1 (TD-88). |
| The SPA computes the live build and mixed line | Low | The rule would live in two places; the server tests it once in Go. |
| Hash routing | Low | The docs fix real paths such as `/runs/{id}`, and the server already returns `index.html` for them. |
| Lazy-loaded screens | Low | An old tab would ask for a hashed chunk the new binary no longer has. |
| An embedded font | Medium | Common UI fonts are OFL, outside the allowed licences. |
| `license-checker` for npm licences | Low | Needs the network and a tool; a Go test over the lockfile needs neither. |
| A TLS proxy in the test harness | Medium | Certificate code for no gain while Chromium accepts `__Host-` cookies on `localhost`. |
| Separate agent containers for browser tests | Medium | The e2e helpers already run real agents in process. |
| Server-side approval and environment filters | Low | Short lists; the browser filters on fields the items already carry. |

## Consequences

**Positive**

- One binary serves API and UI; a plain Go build still works and shows the placeholder.
- A replica keeps no stream state: any replica serves a reconnect, and a restart loses no line.
- Live logs add nothing to the agent write path. At target scale the UI adds about 50 HTTP requests and about 450 short queries per second.
- CSP and text-only rendering stop script injection through log lines and names; framing is refused.
- TD-33 is resolved, and approval buttons always match what the approve call allows.

**Negative**

- Each open log viewer costs two queries a second, and a line can take up to about 2.2 s to arrive.
- A revoked session can read a live log for up to 5 minutes.
- `deployments/current` reads the project's whole deployment-job history on each call (TD-88).
- Builds and browser tests need Docker; the browser tests run only with `MZ_WEB_E2E=1`.
- Ten section 16 additions and the open item 18.5 refresh stay deferred (TD-76 to TD-85).

## Revisit when

- Open streams are a visible share of database load, many people watch one dispatch, or delivery must be under a second: a per-replica fan-out or a shared per-dispatch poll (TD-86).
- A user can exhaust a replica's streams: a per-user cap and a setting (TD-87).
- `deployments/current` p95 passes 100 ms: a current-deployment row written on completion (TD-88).
- The bundle passes about 500 KB gzip: code splitting, with the old-tab problem solved.
- A brand decision names a font with an allowed licence.
- Chromium refuses `__Host-` cookies on `localhost`: the TLS proxy in the harness.

## As built

M14 follows the decision above, with these refinements:

- **Parameters come from the root file's declarations, not from a compile.** The queue path's
  compile fails every required parameter ("has no default, and the run does not set it"), and
  compiled parameters carry no `displayName` or `values`. So `runs.Creator.Parameters` resolves
  the branch as queueing does, fetches the mirror, reads the root file at that commit, and parses
  its `parameters` with `template.RootParams`; defaults and values are converted with the Plan's
  own conversion (`compiler.Value`). A missing branch, a missing file or a bad declaration
  answers `422` with the queue path's diagnostics. A default is not type-checked here; queueing
  still checks it.
- **A deployed-where cell follows its newest deployment job.** The newest started deployment job
  of the pipeline to the environment (by `started_at`, then id) decides the cell: a job with a
  `targets` snapshot makes a VM cell, read over the targets of that job's instances in that run;
  any other makes a pool cell. "The environment has resources", the earlier rule, would leave
  pool deployments empty and show tag subsets as mixed for good. `mixed` names the newest other
  build, `total` counts every target of the snapshot, and a target with no build counts but
  never wins.
- **The `dispatches` index covers both passing results.** A deployment that ended
  `SucceededWithIssues` counts as deployed (open item 18.3), so the partial index is
  `dispatches_lifecycle_succeeded_idx ON dispatches (environment_resource_id, id) WHERE hook =
  'lifecycle' AND result IN ('Succeeded', 'SucceededWithIssues')`, not `result = 'Succeeded'`
  as "Data" says. The other two are `runs_pipeline_id_idx` and `run_jobs_environment_idx`.
- **The `step` event carries `name`.** Its data is `{seq, name, status, result}`, with `result`
  left out while the step runs. It is sent for every step on the stream's first poll and then on
  change, so a reconnect gets the current states, and it has no `id`.
- **Failing items carry `failedRun`.** Under the failing rule `lastRun` can be a later redeploy
  that succeeded, so each `failing=true` item also carries the failed run, which the Dashboard row
  opens. `firstError` walks stages in plan order and job instances in creation order; within an
  instance, each dispatch's step issues by `seq`, then the dispatch's issues, then the
  instance's. `failingSince` is the earliest `finishedAt` in the streak.
- **Smaller shapes.** `GET /api/tasks` items carry `inputs` (name, type, required, default,
  options) for the Tasks detail view, and no `id`. `GET /api/runs` without `project` is `400`.
  `cannotApproveReason` is left out when `canApprove` is `true`; the approve and reject answers
  read `not_pending` when the decision closed the approval, else `already_decided`.
- **Serving.** `serve.go` mounts the API at `"/api/"` and the SPA at `"/"`. Every API, agent,
  hook and git proxy route was already under `/api/`, so only paths that used to answer a JSON
  `404` change.
- **Measured.** While one session held the full 1,000 streams at the 1 s tick, an agent
  heartbeat took at most 11 ms and a log write at most 14 ms (20 ms under `-race`).
- **Browser tests.** Chromium accepted the `Secure` `__Host-` cookie on `http://localhost`, so
  no TLS proxy was needed. The seed holds projects `web` and `platform`, and users `admin`,
  `relmgr`, `dev.a`, `viewer` and `newcomer` with one known, test-only password.
  `scripts/web.sh e2e flows/<file>` runs one spec; output lands in `bin/web-e2e/`.
- **Not built.** Run-page actions to start a manual stage or authorize a fork run (both waits are
  labelled), an `Origin` check beside `X-Requested-With`, and pre-compressed assets.
