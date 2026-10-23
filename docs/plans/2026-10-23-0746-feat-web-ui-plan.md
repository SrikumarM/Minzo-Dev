---
title: Web UI - Plan
type: feat
date: 2026-10-23
topic: web-ui
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
deepened: 2026-10-23
---

# Web UI - Plan

## Goal Capsule

- **Objective:** A CI/CD engineer or release approver opens the server in a browser and, without curl or the database, sees which pipelines are failing, which releases wait for their approval, which build runs in which environment, and whether the agents can take work, then acts on it: queues a run, follows its live log, approves or rejects a release, redeploys an older build, and administers environments, agents, tokens, connections, the library and users. The SPA ships inside the `ci-server` binary.
- **Product authority:** docs/roadmap.md "M14: Web UI (React SPA)" and its "UI checks", then docs/web-ui.md (screens, rules, section 16 API additions, section 18 open items), then docs/api/rest.md, docs/rbac.md, docs/security.md, docs/architecture.md section 4, docs/TRADEMARKS.md. The user directed this run to settle every decision from those docs without questions, to cut anything the M14 items and Accept-when do not justify, and (through the caller) to follow the frontend-design skill's process and quality floor. Every pending API addition and open item those pages leave for M14 is settled below with its source. M15 (examples, golden plans, `test/e2e/run.sh`) and the post-v1 list are not active scope.
- **Execution profile:** Work happens on `main`. Go builds and tests run only through `MSYS_NO_PATHCONV=1 scripts/dev.sh ...` in the `golang:1.27` container, with `pipelines-testdb` (PostgreSQL 16) and `pipelines-tests3` (SeaweedFS) on network `pipelines-dev`. Every JavaScript install, build and browser test runs in a pinned Docker image, never on the host; host Node v20.20.2 is not used. Any Docker volume, cache or data folder lives under `bin/` in the repo. Go dependencies stay within docs/architecture.md section 4. Every shortcut gets a `shortcut: <limit>, <when to upgrade> (TD-nn)` comment and a docs/tech-debt.md row; the next free number is TD-76. Third-party CI product names appear only in docs/migration/ and internal/server/gitprovider/kinds.go, and the UI never names the product behind the `ms-git-repos` kind. Once M14 is complete, commit it and push to `origin main` (user-directed).
- **Means:** a React SPA built with esbuild in a pinned Node image, embedded with `go:embed` and served by `ci-server` beside `/api/`, using the existing REST routes plus a short list of additions (Key Decisions; KTD1, KTD3, KTD8). ADR 0021 records the architecture.
- **Stop conditions:** a browser flow in R43 cannot pass without an API addition this plan defers; or the SPA needs a dependency whose licence is outside Apache-2.0, MIT, BSD or ISC; or a test finds a secret value rendered in the page.
- **Open blockers:** none.

---

## Product Contract

### Summary

`ci-server` serves a React SPA at every non-API path. It has the fourteen screens docs/web-ui.md specifies, a design of its own that names no company brand, and live logs over Server-Sent Events. The server gains only the API additions the M14 screens and the roadmap's browser flows need. Every other section 16 addition is deferred and recorded as debt. Browser tests drive the roadmap's UI checks against a real server and database.

### Problem Frame

M1 to M12 built the engine behind a REST API only. A Release Manager learns that a production stage waits for approval only by polling `GET /api/approvals`, and TD-11 already notes that approvals expire unnoticed. Developers read logs page by page with curl, and nobody can see at a glance which build runs on which target after a rolling deployment halts halfway. The `make web` target only prints "The web UI arrives in milestone M14.", and no `web/` folder exists. docs/web-ui.md specifies the screens, but it leaves thirteen API additions and five open items for M14, and the roadmap asks for "the brand kit" without saying which one. The repo is vendor-neutral and Apache-2.0, so a company identity cannot simply be applied.

### Actors

- A1. CI/CD engineer (Developer role): queues runs, reads failures and logs, manages pipelines and connections where permitted.
- A2. Release approver (Release Manager role): decides pending approvals, redeploys, cancels; often on a phone, away from a desk.
- A3. Platform admin (Admin role, global): manages pools, agents, registration tokens, users, roles, projects; reads the audit log.
- A4. Viewer: reads everything in their projects, changes nothing.

### Key Decisions

- **No company brand applies.** The docs name no brand kit: docs/TRADEMARKS.md says the platform is not affiliated with any vendor and its name is not final (O1), and docs/roadmap.md M14 says "the brand kit" without defining it. The project's own visual identity, written in R1, is the brand kit. No Batik Air, Lion Group or other company colours, logos or fonts are imported. Governs R1, R2, R17.
- **Design before markup, following the frontend-design skill (user-directed through the caller).** The roadmap's "front-end design guidelines" are this skill, since the docs name no other. The audience and primary job match docs/web-ui.md section 3. Governs R1 to R6.
- **The rendered UI uses the sentence-case labels in docs/web-ui.md section 2, not the capitals in its ASCII sketches.** The sketches show layout only. The section 2 table is the label contract, and the frontend-design skill rules out all-caps labels. Governs R4.
- **Toolchain: React with esbuild as the only build tool, plain JavaScript with JSX, no TypeScript.** Vite was rejected because it adds a bundler, a dev server and a plugin chain that one esbuild call does not need. TypeScript was rejected because esbuild only strips types, so checking them needs `tsc`, a second toolchain. Routing, fetch and styling are small house code over the platform, so no router, state, CSS or component library is needed. Governs R7, R8.
- **JavaScript runs only in Docker.** Host Node is not relied on, and keeping `node_modules` out of the working tree matters because the brand lint walks every folder except `.git` and `bin`. Governs R9.
- **The built bundle is not committed, and plain Go builds stay Node-free.** Committing the minified bundle was rejected: every UI change would produce large diffs, and the lint walk would have to scan vendor code. Governs R11, R12.
- **Live logs use SSE, as docs/web-ui.md, docs/architecture.md and roadmap M14 all specify.** Polling the paged log route every 2 s would need no server work. It was rejected because three authorities name SSE, and SSE is the only connection held to the 3 s live-log target. The event format rest.md proposes is adopted as final. Governs R30, R41.
- **Everything else polls at the docs/web-ui.md rates.** This settles docs/web-ui.md open item 18.2 at its default: no SSE for the run page in v1. Governs R21.
- **Only the API additions a v1 screen or browser flow needs ship, and each is the smallest form that serves them.** A11 ships the live build and the mixed line only, because that is what the UI check covers. The other four status lines repeat what the failing and approvals panels already show. Approval and environment project filters run in the browser over fields the items already carry (`project`, `runId`), because pending approvals and environments are short lists. Governs R34 to R41.
- **The npm licence check (TD-33) is a Go lint test over the lockfile.** It reuses the M4 pattern and needs no network or extra tool, where `license-checker` would add both. Governs R10.
- **The browser flows are the roadmap's "UI checks" list.** That section is not empty, so no new flow list is invented. One smoke flow is added: it visits every navigation screen as an admin, because the listed flows do not reach the admin screens. Governs R43, R44.

### Requirements

**Design and brand**

- R1. Before any markup, a design plan is written into docs/web-ui.md as a new "Visual design" section. It covers four to six named hex colours with their roles, the typefaces and their roles with a type scale, a layout concept with ASCII wireframes of the shell, Dashboard, Run page and Approvals inbox, alignment guidance, and the design principles. Its brief: CI/CD engineers and release approvers who operate pipelines, agents and deployments, whose primary job is to see what is failing, what waits for approval and what is deployed where.
- R2. The design plan records a review against that brief and names every generic default it revised. The defaults to check are the frontend-design skill's list: cream with a terracotta accent, near-black with one acid accent, the broadsheet layout, the SaaS card kit, an all-caps eyebrow over every heading, meta strings joined with middle dots, `WORD — fragment` labels, tinted near-black for black, a monospace face for small labels, and arrows appended to links. Exception: the `ran · waited` duration format is pinned by docs/web-ui.md section 2 and stays.
- R3. Typefaces are system font stacks or font files embedded in the binary under Apache-2.0, MIT, BSD or ISC. The page loads nothing from another origin, so it works on an isolated network. The log viewer may use a monospace face, because log text is fixed-width output.
- R4. Every status shows an icon and the sentence-case text label from docs/web-ui.md section 2. Colour is never the only signal.
- R5. Quality floor: every screen works from 360 px wide upwards, and the Approvals inbox and Dashboard are fully usable on a phone. Every interactive element shows a visible keyboard focus and can be reached and used from the keyboard. Text and status colours meet WCAG 2.2 AA contrast. Animation stops when the user prefers reduced motion.
- R6. Copy is plain and sentence case, and buttons name their action ("Approve & Release", "Queue run"). An error says what went wrong and how to fix it. An empty state says what belongs there and offers the action that adds it, when the user has the permission. The UI names git-host kinds by their identifiers (`github`, `gitlab`, `ms-git-repos`, `generic-git`) and never names the product behind `ms-git-repos` or any third-party CI product.

**Toolchain and packaging**

- R7. The SPA lives in `web/` and builds with esbuild into hashed static files. Exact versions are pinned with a lockfile.
- R8. Runtime dependencies are limited to `react` and `react-dom`. Any further dependency needs a recorded reason the platform cannot cover.
- R9. Install, build and browser tests run in pinned Docker images through a repo script or `make` target, with caches under `bin/`. No step needs Node on the host, and no step leaves `node_modules` in the working tree.
- R10. A lint test fails `make test` when a package in `web/package-lock.json` has a licence outside Apache-2.0, MIT, BSD or ISC, or when a package bundled into the SPA is missing from `NOTICE`. This resolves TD-33.
- R11. `ci-server` embeds the built SPA with `go:embed`. When the bundle is missing, `/` serves a placeholder that says the UI was not built and names the build command. `go build`, `go vet` and `go test` pass without a Node step.
- R12. `make web` builds the bundle in Docker, and deploy/server.Dockerfile builds it in a pinned Node stage before the Go build. The released image always carries the real UI.
- R13. Web source files carry the SPDX header and pass the brand-word lint like every other source file.

**Serving and security**

- R14. Every `GET` outside `/api/`, `/download/` and the git proxy path returns the SPA's `index.html`, so deep links such as `/runs/{id}` and `/p/{project}/environments/{id}` load directly. `index.html` is never cached. Hashed assets are cached for a long time.
- R15. SPA responses carry a Content-Security-Policy that allows scripts, styles, fonts, images and connections from the same origin only, with no inline script and `frame-ancestors 'none'`. They also send `X-Content-Type-Options: nosniff` and a referrer policy that keeps paths on this origin. docs/security.md gains the matching threat row.
- R16. The SPA authenticates only with the existing `__Host-ci_session` cookie. It sends `X-Requested-With: ci` on login and on every mutation, and it never stores a token, password or secret value in browser storage. A per-viewer convenience such as the last project may be stored.

**Shell and shared rules**

- R17. The shell has the top bar (project picker, user menu with My account and Sign out) and the left navigation of docs/web-ui.md section 1, with those routes. The top bar shows the working product name as a plain-text wordmark, defined in one place so open item O1 can change it. The last project is remembered, and after login the user lands on its Dashboard.
- R18. The SPA derives the effective role per project from `GET /api/me` and `GET /api/roles` under docs/rbac.md's override rule. It hides an action the user lacks, and on `/runs/{id}` it uses the run's own project. A `403` still shows like any other error.
- R19. Errors follow the docs/web-ui.md section 2 table. A `401` goes to Login and returns to the same page after sign-in. A `422` lists each diagnostic as `file:line:col  message`. A failed panel shows Retry and the rest of the screen keeps working.
- R20. Times show in the browser's zone, relative under 7 days, with the absolute time and zone on hover. A run's duration shows as elapsed time from start to finish, or to now while it runs; the "ran · waited" split is deferred (Scope Boundaries).
- R21. Lists and the Dashboard poll every 15 s, and the run page polls its timeline every 5 s until the run is final. Polling stops while the tab is hidden, and one refresh runs when it becomes visible again.

**Screens**

- R22. Login and My account: as docs/web-ui.md section 4, including the forced "Choose a password" step on `mustChangePassword` and the `401` and `429` messages. My account offers password change and API tokens, and shows a new token's value once with Copy.
- R23. Dashboard: the five panels of docs/web-ui.md section 3, each loading and failing on its own. Failing pipelines applies the failing rule through A2 and treats `SucceededWithIssues` as passing (open item 18.3, default kept). Pending approvals shows Approve & Release and Reject on rows with `canApprove`. Agents shows per-pool counts and offline deployment targets. Recent runs shows the last 10 runs.
- R24. What's deployed where: one row per pipeline with a deployment job, one column per environment ordered by environment id (open item 18.1, default kept). Each cell shows the live build (build number, short SHA, age, requester, and "Redeploy of `<build>`" when it applies) and the line "Mixed: n of m targets on `<build>`" when targets differ. An empty cell shows `-`, and a click opens the run.
- R25. Pipelines: the Pipelines tab shows each pipeline with its last run, sorts by last run or name, filters by name or repository, and offers New pipeline with compile diagnostics. The Runs tab lists the project's runs newest first, filterable by pipeline. The pipeline page shows the header and the run history, with no Edit action (A6 deferred).
- R26. Queue dialog: branch, then runtime parameters loaded for that branch with one field per parameter type as the docs/web-ui.md section 5 table says, then variable rows with the YAML-wins note. Queue goes to the new run. A `422` lists the diagnostics and keeps the user's input. Run new on the run page opens the dialog filled with that run's branch and parameters.
- R27. Run page header and summary: status, build number, pipeline, reason, requester, branch, short SHA, start time, duration, redeploy source link, and the Cancel, Redeploy and Run new actions with the visibility rules of docs/web-ui.md section 6. The summary shows pinned resources, parameters, artifacts (name, size, SHA-256; no download), error issues linked to their log lines, and git status.
- R28. Stage graph: stages drawn from the plan's stages and `dependsOn`, each box with name, status label, duration and its jobs. A waiting stage shows "Pending approval: `<environment>`, n of m" with Approve & Release when `canApprove`, or "Waiting for lock on `<environment>`". A skipped stage shows "Skipped" and adds a reason only when the timeline carries one (open item 18.4: no new field).
- R29. Jobs view and dispatch grid: the stage, job, dispatch and step tree, where a step opens its log. A deployment job with VM targets shows one row per batch and one cell per target (resource, agent, hook, status). Batches skipped by the halt rule show as Skipped, and `on.failure` and `on.success` dispatches show under their target.
- R30. Log viewer: a finished dispatch loads its stored lines page by page. A running dispatch streams over SSE with Follow on by default, and scrolling up turns Follow off. A dropped stream resumes after the last line received. `##[section]`, `##[error]` and `##[warning]` lines are styled. Lines are shown as received (already masked) and are never rendered as HTML.
- R31. Approvals inbox: the Pending and Decided tabs, all readable projects with a project filter, oldest request first, and an approval count badge in the navigation. Cards follow docs/environments-and-approvals.md section 7. Approve & Release and Reject (each with a comment) show only when `canApprove`; otherwise `cannotApproveReason` becomes a sentence, for example "You requested this run".
- R32. Environments: the list shows name and resource count and offers New environment. The environment page has a Resources tab and a Checks tab, and no Deployments tab (A9 deferred). Resources shows agent status, enabled and tags, edits tags, and removes a resource after a confirmation that the agent stays in its pool; its empty state links to Registration tokens. Checks is read-only without `environments.manage`. With it, Checks is an ordered editor with one form per kind, saved as the whole list, with a `422` shown next to the failing check.
- R33. Pools and agents, Registration tokens, Connections, Library, Tasks, Users and roles, and Audit log: as docs/web-ui.md sections 9 to 15, with these limits. A new token's or one-time password's value shows once and is gone when the dialog closes. Connection secrets show "Set" with Replace and never a value. Secret variables show "Secret" and never a value. Tasks has no import button. The audit log filters an action area in the browser over the loaded pages.

**API additions in this milestone**

- R34. Run objects gain `project` (A4, the project part only).
- R35. `GET /api/runs` lists runs newest first with `project`, `pipelineId`, `limit` and `cursor`, for the Runs tab, the pipeline page and Recent runs (A3, filters reduced).
- R36. `GET /api/projects/{p}/pipelines` gains `lastRun` per pipeline and the `failing=true` filter, which applies the docs/web-ui.md failing rule and returns `firstError`, `failureStreak` and `failingSince` (A2 whole).
- R37. `GET /api/projects/{p}/pipelines/{id}/parameters?branch=` returns the root parameters compiled at that branch, with the same diagnostics as queueing when the branch or YAML is bad (A5).
- R38. Approval items gain `canApprove` and `cannotApproveReason`, computed by the same rules the approve call enforces so the two cannot disagree (A8, the fields only).
- R39. `GET /api/projects/{p}/deployments/current` returns, per pipeline and environment, the live run by the docs/web-ui.md rule, and for VM environments the build each target runs, from which the mixed line is drawn (A11, reduced to R24's content).
- R40. `GET /api/tasks` lists the built-in tasks with name, versions and `builtIn`, as docs/api/rest.md already documents. The route is missing from the code today.
- R41. `GET /api/dispatches/{id}/logs?stream=1` streams new lines as SSE in rest.md's event format (`log` with id `<stepSeq>:<lineNo>`, `step`, `end`). It resumes after `Last-Event-ID` and closes when the dispatch is final. It needs the same permission as the paged route and works on any server replica.

**Tests and acceptance**

- R42. Each new or changed API route has Go tests against `pipelines-testdb`, including permission denials, and `canApprove` is tested against the approve call for every `cannotApproveReason`.
- R43. Browser tests in a real browser cover the roadmap "UI checks": login (with the forced password change), the approvals inbox decision, a live log arriving while the dispatch runs, redeploy from the run page, the agent list showing an agent going offline, a failed run under Failing pipelines, a pending approval approved from the Dashboard panel, and the deployed-where grid after a successful deploy and after a halted rolling deploy shown as mixed.
- R44. One smoke flow opens every navigation screen as an admin and fails on any error panel or browser console error.
- R45. The browser tests run against a `ci-server` built from the working tree with the embedded bundle, on `pipelines-testdb` and `pipelines-tests3`. Agents may be simulated through the public agent protocol. All of it runs from one command, inside Docker.
- R46. Pure SPA logic with branches (effective-role derivation, the failing and status label mapping, duration and relative-time formatting, log line styling) has small self-checks that run in the Node container without an added test dependency.

**Docs and debt**

- R47. docs/web-ui.md, docs/api/rest.md, docs/security.md, docs/roadmap.md (M14 "Done" summary) and docs/tech-debt.md match what ships. docs/api/rest.md documents each added route and field and marks the SSE format settled. docs/web-ui.md section 16 keeps each deferred addition listed with its TD id, and each gets a docs/tech-debt.md row from TD-76 upward.

### Key Flows

- F1. Approve a release from a phone
  - **Trigger:** a production stage waits for approval; the Release Manager opens the server on a phone.
  - **Actors:** A2
  - **Steps:** Login (R22) lands on the last project's Dashboard; the Pending approvals panel shows the row with the time to expiry (R23); Approve & Release opens the comment dialog; on success the row leaves the panel and the run's stage graph shows the stage running (R28).
  - **Covered by:** R5, R23, R31, R38
- F2. Find and read a failure
  - **Trigger:** a push breaks a pipeline.
  - **Actors:** A1
  - **Steps:** Failing pipelines lists the pipeline with its first error (R23, R36); the row opens the run; the error links to its log line (R27); the log viewer opens at that step (R30).
  - **Covered by:** R23, R27, R30, R36
- F3. Queue a run and follow it live
  - **Trigger:** an engineer wants a run with different parameters.
  - **Actors:** A1
  - **Steps:** The pipeline page's Run pipeline opens the queue dialog; the branch loads its parameters (R26, R37); Queue opens the run page; the running step's log streams (R30, R41).
  - **Covered by:** R26, R29, R30, R37, R41
- F4. Roll back by redeploy
  - **Trigger:** the newest production build misbehaves.
  - **Actors:** A2
  - **Steps:** What's deployed where shows the live build per environment (R24); the engineer opens an older successful run; Redeploy creates the redeploy run and opens it (R27); its production stage waits for approval again.
  - **Covered by:** R24, R27, R31

```mermaid
flowchart TB
  Shell[Shell: top bar with project picker and user menu; left navigation] --> Dash[Dashboard: failing, approvals, deployed where, agents, recent runs]
  Shell --> Pipes[Pipelines and runs]
  Shell --> Inbox[Approvals inbox]
  Shell --> Admin[Environments, pools and agents, tokens, connections, library, tasks, users, audit]
  Dash --> Run[Run page: header, summary, stage graph, jobs and dispatch grid, log viewer]
  Pipes --> Queue[Queue dialog] --> Run
  Inbox --> Run
```

### Acceptance Examples

- AE1. **Covers R31, R38.** Given a pending approval on a run that user `dev.a` requested, when `dev.a` (who holds `releases.approve`) opens the inbox, then the card shows no buttons and reads "You requested this run"; when a Release Manager who is an eligible approver opens it, then Approve & Release and Reject show.
- AE2. **Covers R24, R39.** Given three production targets on build `.3`, and a rolling deployment of build `.4` with `maxParallel: 1` that succeeded on target 1, failed on target 2 and skipped target 3, when the Dashboard loads, then the production cell shows `.3`, the build most targets run, with the line "Mixed: 1 of 3 targets on `.4`", and a click opens the run.
- AE3. **Covers R23, R36.** Given a pipeline whose last default-branch run failed and whose newer run was a redeploy that succeeded, when the Dashboard loads, then the pipeline is listed under Failing pipelines, because redeploy runs are skipped by the failing rule.
- AE4. **Covers R30, R41.** Given a running dispatch whose stream drops after line `3:41`, when the browser reconnects, then the next line shown is `3:42`, no line repeats, and Follow stays as the user left it.
- AE5. **Covers R11.** Given a checkout where the SPA was never built, when `scripts/dev.sh make test` runs, then the Go build and tests pass and `GET /` returns the placeholder page naming the build command.
- AE6. **Covers R18.** Given a global Admin who is a Viewer in project `platform`, when they open a `platform` run, then Cancel, Redeploy and Run new are hidden; on `/admin/users` the admin write actions still show.
- AE7. **Covers R22.** Given an account created by `bootstrap-admin`, when it signs in, then the "Choose a password" form shows before any other screen, and no other screen loads until the change succeeds.
- AE8. **Covers R15, R30.** Given a log line containing `<img src=x onerror=alert(1)>`, when it shows in the log viewer, then it shows as literal text and no script runs.

### Scope Boundaries

Deferred for later (each gets a docs/tech-debt.md row):

- Runs list filters by branch, result, reason and requester, and the per-run stage strip (rest of A3).
- `sourceMessage` (commit message) on runs: the store holds no commit message today. Lists show branch and short SHA instead.
- `waitedSeconds` and the "ran · waited" split (rest of A4): the store does not record how long a stage waited for the environment lock. Durations show elapsed time (R20).
- Pipeline edit, including `statusName` (A6).
- Artifact download from the browser (A7): a presigned URL would point the browser at object storage, which may not be reachable from user networks or allowed by R15. The run page lists artifacts only.
- Server-side `project` and `runId` filters on `GET /api/approvals`, and `GET /api/approvals/{id}` (rest of A8). The browser filters on item fields.
- Environment Deployments tab (A9), and the `project` filter, `lastDeployment` and checks count on the environments list (A10). The browser filters by `project`.
- The Deploying, Pending approval, Waiting for lock and Last attempt failed lines in the deployed-where grid (rest of A11).
- A single-pipeline `GET` route: the pipeline page reads the pipeline from the list.
- Refreshing `gitStatus` after a run is final (open item 18.5): the run page stops polling at final, and a reload shows the latest state.

Outside this milestone:

- docs/web-ui.md section 17 (rerun, test and coverage tabs, work items, folders, panel layout, notifications) stays out of v1.
- Single sign-on, theming switches, internationalisation, and a separate web deployment (docs/architecture.md keeps the SPA embedded).
- Accessibility tooling that needs a licence outside the allowed four, for example an MPL-2.0 axe package. R5 is met by design review and the browser flows.

Considered in planning and not built:

- Run-page actions to start a manual stage or authorize a fork run. docs/web-ui.md specifies neither, and the routes already exist for API callers. The run page labels both waits (KTD6). Revisit when users ask to start stages from the browser.
- Keeping a dialog open when a mutation answers `401` mid-session. R19 sends the user to Login, and the user sees at once that the comment or input is gone. Revisit if lost checks-editor work is reported.
- An `Origin` header check beside `X-Requested-With: ci`. ADR 0012's CSRF design already covers cookie mutations, and the SPA adds no new mutation path.
- Pre-compressed assets in the embed. The bundle is fetched once per release per browser and then cached for good. Revisit for users on slow links.

### Dependencies / Assumptions

- M1 to M12 routes behave as docs/api/rest.md says. The Key Technical Decisions and Implementation Units name each route this plan relies on.
- The halt rule already inserts Skipped dispatch rows for the targets of later batches, so the dispatch grid and mixed counts need no scheduler change (verified: internal/server/scheduler/deploy.go).
- The approve call's eligibility checks currently sit inline in the decide path, so R38 needs them extracted into one shared function. This is a planning task, not a product decision.
- The built-in task catalogue has no exported list accessor, so R40 needs one.
- `runs.Creator.Prepare` compiles at a resolved SHA. R37 reuses that path for a branch and returns its diagnostics.

### Outstanding Questions

None open. Planning answered the four questions left to it:

- The SSE server mechanism: KTD8.
- The pinned images and versions, and one shared server per browser-test run: KTD1, KTD17.
- How the browser tests get a compiling pipeline and the artifacts redeploy needs: KTD17.
- The CSP string and the header split between SPA, API and download responses: KTD3.

### Sources / Research

- docs/roadmap.md "M14: Web UI (React SPA)" and "UI checks": screen list, `go:embed`, browser flows.
- docs/web-ui.md sections 1 to 18: screen contract, shared rules, section 16 additions A1 to A13, section 18 open items.
- docs/architecture.md section 4: allowed Go dependencies and "The React SPA is embedded in the server binary (`go:embed`)".
- docs/TRADEMARKS.md: no affiliation, name not final (O1), SPDX on every source file, `license-checker` for the SPA planned under TD-33.
- docs/tech-debt.md TD-33 (planned for M14), TD-11 (approvals inbox is the only notification).
- docs/security.md line 51 (CSRF: `SameSite=Strict` cookie plus `X-Requested-With: ci`); no CSP statement exists today.
- internal/server/api/server.go route table: A1, A12 and A13 exist; no runs list, tasks, parameters, artifact download or deployments route; approvals read only `status`.
- internal/server/api/logs.go: the paged log route only; no SSE code exists.
- internal/server/api/timeline.go: dispatches carry `hook`, `batchNo`, `resource` and `agent`.
- internal/lint/walk_test.go, brand_test.go, spdx_test.go, license_test.go: the walk skips only `.git` and `bin`; SPDX covers Go, shell, PowerShell, YAML and Dockerfiles; the licence check reads Go modules only.
- Makefile `web` target and deploy/server.Dockerfile: there is no Node step today.
- Frontend design process and quality floor: the frontend-design skill (user-directed through the caller).

---

## Planning Contract

Product Contract preservation: Product Contract unchanged. Outstanding Questions now names the KTDs that answer its four planning questions, and Scope Boundaries gains a "Considered in planning and not built" list of mechanisms, not product scope.

### Key Technical Decisions

- KTD1. **One script runs every JavaScript step in pinned images.** `scripts/web.sh` has three commands: `lock` regenerates `web/package-lock.json` from `web/package.json`, `build` runs `npm ci`, `node --test src/lib/` and `node build.mjs`, and `e2e` runs the browser tests (KTD17). `lock` and `build` use `node:24.21.0-trixie-slim`. `e2e` uses `mcr.microsoft.com/playwright:v<version>-noble`, with the version read from the exact `@playwright/test` pin in `web/package.json`, so the image and the package cannot drift. The pins are react and react-dom 19.3.0, esbuild 0.28.2 and @playwright/test 1.63.0, each published at least two weeks before 2026-10-23. `web/` enters the container as a tar without `node_modules` and `dist`. Only `dist/`, the lockfile or `bin/web-e2e/` come back, and `build` first empties the host's `web/dist/` except `.gitkeep`. No cache volume is mounted. `make web` calls `scripts/web.sh build`. `deploy/server.Dockerfile` gains a `web` stage on the same Node tag that runs the same two node steps, and the Go stage copies `web/dist` from it before `go build`. Governs R7 to R9, R12.
- KTD2. **Lints cover the web sources and the lockfile.** `internal/lint/npm_license_test.go` reads the lockfile's `packages` map. It fails when an entry's `license` is not MIT, ISC, Apache-2.0, BSD-2-Clause or BSD-3-Clause; an `OR` expression passes when one side does. It also fails when an entry without `"dev": true` is missing from `NOTICE`, and when the lockfile is missing. `walk_test.go` skips `web/dist` beside `.git` and `bin`. `needsSPDX` adds `.js`, `.jsx`, `.mjs`, `.css` and `.html`, with the header in that language's comment on line 1. Governs R10, R13; resolves TD-33.
- KTD3. **Package `web` serves the SPA as ADR 0021 "Embedding and serving" and "Security headers" state.** `Handler()` wraps an unexported handler over an `fs.FS`, so tests drive it with `fstest.MapFS` for both the built and the unbuilt case. `serve.go` mounts the API at `"/api/"` and `web.Handler()` at `"/"`. Its TLS config gains `NextProtos: h2, http/1.1`: `serve.go` wraps the listener itself, so Go never adds HTTP/2, and a browser holding log streams and polls would hit the six-connection HTTP/1.1 limit. Governs R11, R14, R15.
- KTD4. **The SPA keeps its logic in pure modules and its errors in one wrapper.** `web/src/lib/*.js` holds the router, fetch wrapper, role, status, time and log-line logic with no JSX and no React import, so `node --test` loads it. React lives in `hooks.js`, `logstream.jsx`, `screens/` and `ui/`. `style.css` holds the U1 tokens on `:root`. The fetch wrapper sends `X-Requested-With: ci` on every call. It maps a `401` to `/login?next=` (except on the login call) and `403 password_change_required` to the Choose a password view. It shows any other `4xx` as the server's message, beside the action or in the panel, with no Retry. A network error or `5xx` shows Retry in the failed panel only. Governs R16, R19, R21.
- KTD5. **Roles and landing follow the override rule, and no screen fails for a missing global role.** `lib/roles.js` uses the role in the item's project, else the global role, on project screens and `/runs/{id}`, and the global role on global screens (AE6). After sign-in the user goes to `next` only when it is a path the router knows, starting with one `/` and not with `//` or `/\`, so a crafted link cannot send a fresh session to another site. Otherwise the user goes to `ci.lastProject` when `GET /api/projects` still lists it, else to the first listed project. With no project, a "No projects yet" screen says an administrator must give the account a role, and My account and Sign out still work. The approvals badge polls only when the user holds a role. The Agents panel shows pool counts only with a global role that reads, because `GET /api/pools` is global, and it always lists offline targets. Governs R17, R18, R23.
- KTD6. **The run page polls the run and its timeline, and shows only actions the server allows.** `GET /api/runs/{id}` and the timeline poll together every 5 s until the run's status is `completed`, because the timeline carries no run status. Cancel shows while the run is not final. Redeploy shows when the result is `Succeeded`, the run is not a redeploy or a pull request run, and none of the run's own artifacts has `pruned: true`; this is section 6's rule plus the refusals of `runs/redeploy.go` the page can see. Refusals it cannot see (a pruned artifact of a pinned pipeline-resource run, no artifacts anywhere, an old plan version) come back as the call's `409` with the server's reason. A stage waiting with reason `manual` reads "Waiting for manual start", and a run waiting with reason `fork` reads "Waiting for authorization", with no action (Scope Boundaries). An error issue carries no log position: `protocol.Issue.LineNumber` is a line of a source file. So its link opens the step's log at the first `##[error]` line that contains the issue message, else the step's first `##[error]` line, else its last line (R27, F2). Governs R4, R21, R27, R28.
- KTD7. **The log viewer shows one dispatch, paged when final and streamed while not.** Selecting a step opens its dispatch and scrolls to the step. A dispatch whose timeline status is `completed` loads 1,000 lines per page with Load more, paging until it reaches a target line. Any other dispatch opens `EventSource` on `?stream=1` and closes it on `end`. When the source reaches `CLOSED`, the viewer calls `GET /api/me` (a `401` goes to Login), waits 5 s and reopens with `&after=<last id>`. Lines are React text children; `lineKind` picks a class and hides the `##[...]` prefix. While streaming, the viewer keeps the newest 10,000 lines (TD-90) and, once it drops any, shows "Showing the newest 10,000 lines" above them. An empty log reads "Waiting for output" while the dispatch runs, "This step produced no output" when it is final, and "This step did not run" when it was skipped. While a dropped stream waits to reopen, a status line reads "Reconnecting". Governs R6, R30, AE4, AE8.
- KTD8. **Live logs stream from a per-stream database poll, as ADR 0021 "Live logs over SSE" states.** `streamLogs` in `internal/server/api/logstream.go` runs on `?stream=1` after the route's existing gates. A new `store.DispatchStream` returns the final flag, the result and the step records in one query, and lines come from `store.LogPage` 200 at a time. The state is read before the lines, so `end` follows every stored line. Once the first byte is written, an error ends the stream and never writes a JSON body. The poll and the per-replica cap carry TD-86 and TD-87. Conflict call-out: one signed-in user can hold up to the 1,000-stream cap, at two short queries per stream per second against a pool of max(4, CPUs) connections. ADR 0021 settled "no per-user cap" (TD-87), so the plan keeps it, records the risk, and U10 measures that open streams do not delay a heartbeat. Governs R41.
- KTD9. **Migration 0010 records each deployment job's environment.** `migrations/0010_web.sql` adds `runs_pipeline_id_idx`, the column `run_jobs.environment` with the two partial indexes of ADR 0021 "Data" (the `dispatches` one covering `Succeeded` and `SucceededWithIssues`, KTD14), and a backfill. The backfill reaches `runs.plan` through `run_jobs.stage_id` and `run_stages.name`, then takes the plan job's `environment.name` by job name, so matrix and parallel instances all get it. `newJobs` builds rows from the same plan, so every deployment row matches; a NULL on a deployment row is a bug the migration test catches. `store.NewJob` gains `Environment`, which `newJobs` in `scheduler/decide.go` fills from the plan job. Governs R36, R39.
- KTD10. **Runs carry their project and list per project.** `runJSON` gains `project` on every run answer. `GET /api/runs` requires `project` (`400` without it) and checks it with `inProject` (`404` when unreadable). `pipelineId`, `limit` and `cursor` are optional, newest first, and items add `startedAt` and `finishedAt`. `store.ListRuns` reuses `runCols` (TD-89). Governs R34, R35.
- KTD11. **The failing rule is SQL over counted runs; `firstError` is built in Go.** Every pipeline item gains `lastRun` through a lateral join on `runs_pipeline_id_idx`. `?failing=true` returns failing pipelines only, newest failure first, with `nextCursor` always null. A counted run is completed, built the default branch, is not a redeploy, did not end `Canceled`, and was not stopped by a check. The default branch counts in its full form, with `refs/heads/` added to a short name as `withBranch` does. "Stopped by a check" means `Failed`, with a plan, and no `run_jobs` row `Failed`. A pipeline fails when its newest counted run failed. `failureStreak` counts the counted failures newer than the newest counted non-failure, and `failingSince` is the oldest of them. `firstError` is the first `error` issue of the newest failed run in plan order (step, dispatch, then job instance), or its first diagnostic with stage `""` when it has no plan. That costs four queries per failing pipeline (TD-91). Governs R36, AE3.
- KTD12. **Parameters come from the root file's declarations, not from a compile.** `runs.Creator.Parameters` resolves the branch as `Prepare` does, and a missing branch gives the same diagnostic through `Failed`. It reads the root file at that SHA through the session reader and parses its `parameters` with a new `template.RootParams` built on `decls()`, which starts keeping `displayName`. The answer is `{branch, sha, parameters: [{name, displayName, type, default, values, required}]}`, with `default` and `values` converted as the Plan converts values. The route needs `runs.queue`, answers `404` for a pipeline of another project as `queueRun` does, and applies `queueRun`'s branch check, so a tag, a SHA or a pull-request ref is refused as it would be when queueing. It answers `422` with diagnostics for a declaration error or a missing branch, or `502` when the host fetch fails. Run new sends only the source run's parameters that the branch still declares. Conflict call-out: the brainstorm's system design (not kept in the repo) proposed stopping the queue compile path after compile. `bindRoot` fails every required parameter ("has no default, and the run does not set it"), and the compiled parameters carry no `displayName` or `values`. So that path would answer `422` for any pipeline with a required parameter. R37's product meaning is unchanged. Governs R26, R37.
- KTD13. **One eligibility function decides the field and the call (ADR 0021 "Approval eligibility").** `eligibility` in `internal/server/api/approvals.go` checks in `decide()`'s current order. `not_pending` covers a status other than pending, `Due`, or a run asked to cancel. Then come `no_permission`, `not_approver`, `requester` and `already_decided`. It returns the reason together with today's error, so `decide()` keeps each current status and message unchanged: the three `not_pending` messages and the kind-specific self-approval message. List items set `canApprove` from it, with `store.DecidedBy` reading `approval_decisions` for one page; a stale `true` there only leads to the call's `409`. The approve and reject answers compute it from the decisions read inside the decide transaction, so the decider never sees `true`. `approvalCols` gains the run's requester and its cancel flag. Governs R38, AE1.
- KTD14. **A deployed-where cell follows its newest deployment job, and `liveOf` picks the build.** The endpoint shape is ADR 0021's. Every query stays inside the project: environments and resources join by the project's environment rows, never by name alone. For each pipeline and environment, the newest started deployment job (by `started_at`, then `id`) decides the cell kind. A job with a `targets` snapshot (`resourceType: virtualMachine`) makes a VM cell; any other makes a pool cell. A deployment counts as succeeded when its result passes as `protocol.Passed` does (`Succeeded` or `SucceededWithIssues`), as the halt rule and open item 18.3 already treat it. A pool cell's live build is the newest run whose started deployment jobs to that environment all succeeded. A VM cell's targets are the union of the snapshots of that job's instances in that run. A target whose resource was deleted keeps no build, so the cell may read mixed until the next deployment. Each target runs the build of its newest succeeded lifecycle dispatch of this pipeline, so the partial index on `dispatches` covers both passing results (a correction to ADR 0021 "Data", recorded in U16). `liveOf` returns the build most targets run (the newer on a tie), plus `mixed {count, total, runId, buildNumber}` when targets differ. `total` counts every target in the snapshot, and a target with no build counts but never wins. The cell opens the live run, and the mixed line links to the mixed run. Conflict call-out: the brainstorm's system design (not kept in the repo) keyed the VM rule to "the environment has resources" and counted every current resource. `scheduler/deploy.go` targets per job and by tags, so that rule would leave pool deployments empty and show tag subsets as mixed forever. The query reads the project's whole deployment history (TD-88). Governs R24, R39, AE2.
- KTD15. **The task list reads the catalogue the compiler already holds.** `tasks.Catalog.List()` returns the T1 tasks in catalogue order, and `api.Options` gains `Tasks`, set from `comp.Tasks()` in `serve.go`. `GET /api/tasks` is a global `*.read` route answering `{name, versions, builtIn, inputs}` items with `nextCursor` null, where `inputs` lists each manifest input's name, type, required flag, default and options in manifest order, for the Tasks detail view of docs/web-ui.md section 13. Governs R33, R40.
- KTD16. **The inbox orders Pending oldest first and Decided newest first.** Pending loads every page of `status=pending` and sorts oldest first, which is R31's order. Decided calls `GET /api/approvals` with no status, drops pending items in the browser, and shows newest first with Load more, because decided history is unbounded. `canceled` shows under Decided. A manual approval names its job where an environment approval names its environment. After a `409` or `403` on a decision, the list polls again at once. Governs R31.
- KTD17. **Browser tests run one in-process harness and Playwright in its network namespace, as ADR 0021 "Browser tests" states.** `TestWebHarness` lives in `internal/server/cli/web_e2e_test.go` and runs only with `CI_WEB_E2E=1`. It starts `serve` through `startServe` on `:8080` with `CI_HEARTBEAT_TIMEOUT=15s`, in-process agents built like `startAgentWith`, and a gittest repository behind a `generic-git` connection. Its control API on `:9000` offers `/seed`, `/agents/{n}/stop` and `/done`. Both listeners bind to 127.0.0.1, the harness container publishes no port, and the harness exists only in `_test.go` code, because the control API has no authentication and the seeded passwords are known. Each state-changing flow gets its own seeded pipeline: inbox, Dashboard approval, redeploy, deploy success and halted deploy. Flows assert on the ids `/seed` returns, not on build-number suffixes. The seed holds projects `web` and `platform`, the latter for AE6. The `failOn` parameter defaults to `none`. Playwright runs with `workers: 1` and `retries: 0`, and the harness with `go test -timeout 30m`. `scripts/dev.sh` gains `CI_DEV_ARGS`. `scripts/web.sh e2e` starts the test containers through `scripts/testdb.sh start`, builds the bundle, and starts the harness in the background as `pipelines-webe2e`. It then runs Playwright with `--network container:pipelines-webe2e`, tars traces back to `bin/web-e2e/`, calls `/done` and removes the container. Governs R43 to R45.
- KTD18. **Tech-debt rows take the numbers ADR 0021 gives them.** The table below lists each id, its item and where its `// shortcut:` comment goes. TD-33 moves to the resolved table.

| Id | Item | Comment location |
|---|---|---|
| TD-76 | Runs list filters by branch, result, reason and requester, and the per-run stage strip (rest of A3) | `internal/server/api/runs.go` (`listRuns`) |
| TD-77 | No `sourceMessage` on runs; lists show branch and short SHA | `web/src/ui/RunRef.jsx` |
| TD-78 | No `waitedSeconds`; durations show elapsed time | `web/src/lib/time.js` |
| TD-79 | No pipeline edit or `statusName` change (A6) | `web/src/screens/Pipeline.jsx` |
| TD-80 | No artifact download from the browser (A7) | `web/src/screens/run/Summary.jsx` |
| TD-81 | No server-side `project` or `runId` approval filters, no `GET /api/approvals/{id}` (rest of A8) | `internal/server/api/approvals.go` |
| TD-82 | No environment Deployments tab, and no `project` filter, `lastDeployment` or checks count on the list (A9, A10) | `web/src/screens/Environments.jsx` |
| TD-83 | No Deploying, Pending approval, Waiting for lock or Last attempt failed lines in the grid (rest of A11) | `internal/server/api/deployments.go` |
| TD-84 | No single-pipeline `GET`; the pipeline page reads the list | `web/src/screens/Pipeline.jsx` |
| TD-85 | `gitStatus` is not refreshed after the run is final | `web/src/screens/Run.jsx` |
| TD-86 | Live logs poll the database once a second per open stream | `internal/server/api/logstream.go` |
| TD-87 | Only a per-replica stream cap (1,000, a constant); no per-user cap | `internal/server/api/logstream.go` |
| TD-88 | `deployments/current` groups the project's whole deployment history on each call | `internal/server/store/deployments.go` |
| TD-89 | `GET /api/runs` without `pipelineId` walks runs across projects and reads full rows | `internal/server/store/runs.go` (`ListRuns`) |
| TD-90 | The log viewer keeps only the newest 10,000 lines while streaming | `web/src/logstream.jsx` |
| TD-91 | `failing=true` builds `firstError` with four queries per failing pipeline | `internal/server/api/pipelines.go` |

### High-Level Technical Design

Components and what each serves:

```mermaid
flowchart TB
  B[Browser: SPA bundle] -->|GET /, /p/..., /runs/...| W[web.Handler: index.html, assets, placeholder, CSP]
  B -->|fetch /api/... cookie + X-Requested-With| A[api.Server: gates, existing routes, R34 to R40]
  B -->|EventSource /api/dispatches/id/logs?stream=1| L[streamLogs: 1 s poll per stream]
  A --> DB[(PostgreSQL: runs, run_jobs.environment, dispatches, approvals, log_lines)]
  L --> DB
  AG[Agents] -->|AddLogLines, unchanged| DB
  SCH[Scheduler newJobs] -->|run_jobs.environment| DB
```

The live-log stream, from open to `end`, on any replica:

```mermaid
sequenceDiagram
  participant V as Log viewer
  participant S as streamLogs (any replica)
  participant D as PostgreSQL
  V->>S: GET ?stream=1 (Last-Event-ID or after=s:l)
  S->>S: gates, read check, stream cap
  S-->>V: retry 2000
  loop every 1 s until final, 5 min or shutdown
    S->>D: DispatchStream (state first)
    S->>D: LogPage after cursor, 200 a page, until short
    S-->>V: log events (id s:l), changed step events
  end
  S-->>V: end (when the state read saw final)
  V->>V: close; on a drop: reconnect after the last id
```

How a deployed-where cell is chosen (KTD14):

```mermaid
flowchart TB
  N[Newest started deployment job of pipeline P to environment E] -->|none| E0[Empty cell]
  N -->|no targets snapshot| PC[Pool cell: newest run whose started jobs to E all succeeded]
  N -->|targets snapshot| VM[Each target: newest succeeded lifecycle dispatch of P]
  VM --> LO[liveOf: majority build, newer on a tie]
  LO -->|targets differ| MX[mixed: count on the newest other build, total = snapshot size]
  LO -->|all same| ONE[live only]
```

### Output Structure

```text
web/
  package.json, package-lock.json
  build.mjs, index.html
  embed.go, embed_test.go          package web (Go)
  dist/.gitkeep                    the rest of dist/ is ignored
  src/
    main.jsx, app.jsx, hooks.js, logstream.jsx, style.css
    lib/       router.js, api.js, roles.js, status.js, time.js, logs.js and *.test.js
    ui/        Status, Time, Panel, Dialog, Table, Diagnostics, Icon, RunRef, ApprovalDialog, DeployedGrid
    screens/   Login, Account, Dashboard, Pipelines, Pipeline, QueueDialog, Run (and run/), ChecksEditor,
               Approvals, Environments, Environment, Agents, RegTokens, Connections,
               Library, Tasks, Users, Audit, NotFound
  e2e/
    playwright.config.mjs, setup.mjs, flows/*.spec.js
scripts/web.sh
```

### Assumptions

- Each package entry in a lockfile written by the pinned npm carries a `license` field. An entry without one fails the lint and names the package.
- Chromium in the pinned Playwright image accepts the `Secure` `__Host-` cookie on `http://localhost`. If it refuses, ADR 0021's fallback (a TLS proxy in the harness) applies.
- R27's "linked to their log lines" is met by searching the step's log for the issue's `##[error]` line (KTD6). An executor that finds issues written without a matching log line keeps the step-level link.
- R31's oldest-first order applies to the Pending tab; Decided reads newest first (KTD16).
- A user with no project role lands on "No projects yet" (KTD5). This is an empty state under R6, not a new screen in docs/web-ui.md section 1.

### System-Wide Impact

- **Routing:** the outer mux mounts the API at `/api/` instead of `/`. Agent routes, hooks and the git proxy all sit under `/api/`, so they keep their behaviour. A non-API path that answered a plain `404` now answers the SPA (U3 tests both).
- **Transport:** turning on HTTP/2 lets one browser connection carry many streams, so the per-replica stream cap, not the connection count, bounds log viewers (KTD8).
- **Database:** the UI adds short reads (ADR 0021 "Consequences"), and migration 0010 adds one column and three indexes. Nothing on the agent write path changes.
- **Sessions:** UI polling refreshes `last_seen_at`, so `CI_SESSION_TTL` no longer ends an open, visible tab's session (Risks).
- **Build and release:** the server image gains a Node stage; plain Go builds stay Node-free (R11, R12).

### Sequencing

U1 comes first: no markup exists before the design plan. U2 and U3 follow, so a placeholder build and the lints hold before any screen. U4 precedes U6 and U9. U5 and U7 to U10 are independent of each other. U11 needs U1 to U3. U12 to U14 need U11 and the API units they read. U15 needs every unit before it. U16 comes last.

### Risks

| Risk | Mitigation |
|---|---|
| Migration 0010 runs in one transaction (`migrate.go`), so `ADD COLUMN`, the backfill and the index builds lock `run_jobs`, `runs` and `dispatches` until it commits | Accepted as an upgrade pause that grows with table size; U16 adds an upgrade note to docs/configuration.md: stop old replicas first, expect the pause, and roll back by dropping the column and indexes and the `schema_migrations` row 10 |
| An old replica that still leads the scheduler during a rolling upgrade inserts deployment rows without `environment` | The upgrade note says to stop old replicas before starting new ones; a missed row only leaves a cell stale until that pipeline's next deployment |
| One signed-in user opens streams up to the per-replica cap and slows the shared database pool | Accepted under ADR 0021's settled "no per-user cap" (TD-87, KTD8); U10's load test holds the full cap from one user and shows a heartbeat and a log write are not delayed, and TD-87 names the upgrade |
| A visible tab's polling keeps an idle session alive until its 7-day limit | Accepted; docs/security.md states it (U16), and sign-out or a password reset still ends the session |
| Timing flows (agent offline in about 35 s, live log) flake | One worker, no retries, explicit wait limits from `CI_HEARTBEAT_TIMEOUT=15s`, traces kept in `bin/web-e2e/` |
| `deployments/current` slows on long histories | Partial index on `run_jobs (environment, run_id)`; TD-88 names the upgrade at p95 above 100 ms |
| A proxy buffers or cuts the stream | `X-Accel-Buffering: no`, a 15 s keepalive, and docs/configuration.md's existing proxy note |
| A newer Node patch (24.22.1, a 2026-10-20 security release) is not yet two weeks old | Node only builds the bundle; the bump is one tag in `scripts/web.sh` and the Dockerfile |
| An approver's button and the call disagree | One `eligibility` function; a test runs every reason through the list and the call |

---

## Implementation Units

| U | Title | Main files | Depends on |
|---|---|---|---|
| U1 | Visual design plan | `docs/web-ui.md` | none |
| U2 | JavaScript toolchain, packaging and lints | `web/package*.json`, `web/build.mjs`, `scripts/web.sh`, `Makefile`, `deploy/server.Dockerfile`, `internal/lint/*` | U1 |
| U3 | Embedded SPA serving and headers | `web/embed.go`, `internal/server/cli/serve.go` | U2 |
| U4 | Migration 0010 and the deployment job's environment | `migrations/0010_web.sql`, `store/jobs.go`, `scheduler/decide.go` | none |
| U5 | Run project, runs list and tasks list | `api/runs.go`, `store/runs.go`, `tasks/catalog.go`, `api/tasks.go` | none |
| U6 | Pipelines last run and failing filter | `api/pipelines.go`, `store/pipelines.go` | U4 |
| U7 | Parameters by branch | `runs/parameters.go`, `template/params.go`, `api/pipelines.go` | none |
| U8 | Approval eligibility | `api/approvals.go`, `store/approvals.go` | none |
| U9 | What's deployed where | `api/deployments.go`, `store/deployments.go` | U4 |
| U10 | Live log stream | `api/logstream.go`, `store/logs.go` | none |
| U11 | SPA core, shell, sign-in and account | `web/src/lib/*`, `web/src/app.jsx`, `web/src/ui/*`, `web/src/style.css` | U1, U2, U3 |
| U12 | Dashboard and Approvals inbox | `web/src/screens/Dashboard.jsx`, `Approvals.jsx` | U5, U6, U8, U9, U11 |
| U13 | Pipelines, queue dialog and run page | `web/src/screens/Pipelines.jsx`, `QueueDialog.jsx`, `Run.jsx`, `logstream.jsx` | U5, U6, U7, U8, U10, U11, U12 |
| U14 | Admin screens | `web/src/screens/Environments.jsx` and the global screens | U5, U11 |
| U15 | Browser-test harness and flows | `internal/server/cli/web_e2e_test.go`, `web/e2e/*`, `scripts/dev.sh` | U1 to U14 |
| U16 | Docs and tech debt | `docs/*.md`, `docs/adr/0021-*.md`, `NOTICE` | U1 to U15 |

### U1. Visual design plan

- **Goal:** the project's own visual identity exists as a written, reviewed plan before any markup.
- **Requirements:** R1 to R6; Key Decisions "No company brand applies" and "Design before markup".
- **Dependencies:** none.
- **Files:** `docs/web-ui.md` (new "Visual design" section, listed in its Contents).
- **Approach:**
  1. Follow the frontend-design skill's process: write the design plan, then review it against the brief in R1, then revise.
  2. The plan holds four to six named hex tokens with roles, system font stacks with roles and a type scale (R3), a layout concept, and alignment guidance. It adds Mermaid layout diagrams or fenced plain-text wireframes of the shell, Dashboard, Run page and Approvals inbox at desktop and 360 px widths, plus the design principles.
  3. Each status colour pairs with an icon shape and its section 2 label (R4). Each text and status colour lists its contrast ratio against its background: at least 4.5:1 for text and 3:1 for icons and focus rings (R5).
  4. The review names every default in R2's list, says whether the plan used it, and records each revision and why. Durations show elapsed time (R20, TD-78), so the R2 exception for `ran · waited` matters only once that format ships.
  5. The plan names the one memorable element and the motion rule (a person's action only; none under reduced motion).
- **Patterns to follow:** the frontend-design skill's "Process" and "Restraint and self-critique" sections; docs/web-ui.md sections 1 to 3 for the screens' content.
- **Test expectation:** none -- documentation; U11 turns the tokens into `style.css`, and U15's flows exercise the result.
- **Verification:** the section has every R1 part, a review that covers every R2 default, and contrast ratios that meet R5; it names no company brand and no third-party CI product.

### U2. JavaScript toolchain, packaging and lints

- **Goal:** the SPA builds in Docker into hashed files, the released image carries it, and the lints cover its sources and dependencies.
- **Requirements:** R7 to R10, R12, R13; KTD1, KTD2.
- **Dependencies:** U1.
- **Files:** `web/package.json`, `web/package-lock.json`, `web/build.mjs`, `web/index.html`, `web/src/main.jsx` (renders an empty root until U11), `web/dist/.gitkeep`, `scripts/web.sh`, `Makefile`, `deploy/server.Dockerfile`, `.gitignore`, `.dockerignore`, `NOTICE`, `internal/lint/npm_license_test.go`, `internal/lint/spdx_test.go`, `internal/lint/walk_test.go`.
- **Approach:**
  1. `package.json` pins the four packages exactly per KTD1, with `"private": true` and the Apache-2.0 licence; `scripts/web.sh lock` writes the lockfile.
  2. `build.mjs` makes one esbuild call (ADR 0021 "Toolchain"), reads the metafile and writes `dist/index.html` from the template with root-relative `/assets/` URLs.
  3. `.gitignore` gains `/web/dist/*`, `!/web/dist/.gitkeep` and `/web/node_modules/`. `.dockerignore` gains `web/node_modules` and `web/dist`.
  4. `NOTICE` names react, react-dom and scheduler with their licences.
- **Patterns to follow:** `scripts/dev.sh` (tar in and out, `MSYS_NO_PATHCONV`, SPDX header); `internal/lint/license_test.go` (NOTICE check).
- **Test scenarios:**
  - A lockfile entry with licence `GPL-3.0` fails the npm lint naming it, and `(MIT OR GPL-3.0)` passes.
  - A non-dev entry missing from `NOTICE` fails, and a dev-only entry missing from `NOTICE` passes.
  - A missing lockfile fails the lint.
  - `needsSPDX` is true for `web/src/app.jsx`, `web/style.css`, `web/index.html` and `web/build.mjs`, and false for `web/package.json`.
  - The walk skips `web/dist/assets/main-abc.js`.
- **Verification:** `scripts/web.sh build` leaves `web/dist/index.html` and hashed assets and no `web/node_modules`, `make test` passes, and the server image builds.

### U3. Embedded SPA serving and headers

- **Goal:** `ci-server` serves the SPA at every page path with the security headers, and a plain Go build serves a placeholder.
- **Requirements:** R11, R14, R15; KTD3; AE5, AE8.
- **Dependencies:** U2.
- **Files:** `web/embed.go`, `web/embed_test.go`, `internal/server/cli/serve.go`, `internal/server/cli/serve_test.go`.
- **Approach:** per KTD3 and ADR 0021. The ETag of `index.html` is computed once at start-up.
- **Patterns to follow:** `migrations/embed.go` (`go:embed`); `downloads` in `serve.go` (file serving).
- **Test scenarios:**
  - Covers AE5. With only `.gitkeep`, `GET /` and `GET /runs/7` answer `200` with the placeholder naming `make web`, `no-cache` and the CSP.
  - With a built `index.html`, `GET /p/web/environments/4` answers it with `no-cache` and an `ETag`, and a matching `If-None-Match` answers `304`.
  - `GET /assets/main-abc.js` answers with `immutable` caching, and `GET /assets/missing.js` answers `404`, not `index.html`.
  - `POST /` answers `405`.
  - Every SPA answer carries the exact CSP, `nosniff` and `Referrer-Policy: same-origin`, and an API answer carries no CSP.
  - Through `serve`, `GET /api/me` without a session still answers the JSON `401`, and `GET /download/<agent>` still serves the agent binary.
  - A TLS client offering `h2` gets `ProtoMajor == 2` from `serve`.
- **Verification:** web and cli tests pass, and the server builds without a Node step.

### U4. Migration 0010 and the deployment job's environment

- **Goal:** each deployment job row records its environment, and the indexes the new queries need exist.
- **Requirements:** R36, R39; KTD9.
- **Dependencies:** none.
- **Files:** `migrations/0010_web.sql`, `internal/server/store/jobs.go`, `internal/server/store/jobs_test.go`, `internal/server/scheduler/decide.go`, `internal/server/scheduler/decide_test.go`, `internal/server/store/migrate_test.go`.
- **Approach:** per KTD9, forward only, with the header and comment style of `0009_tasks.sql`.
- **Patterns to follow:** `migrations/0009_tasks.sql`; `CreateJobs` array inserts.
- **Test scenarios:**
  - A run created before the migration with a deployment job to `production` has `environment = 'production'` after it, and no deployment row is left NULL.
  - A matrix deployment job gets the environment on every instance, and a plain job keeps NULL.
  - Two deployment jobs with the same name in different stages get their own environments.
  - The scheduler's `newJobs` sets the environment of a deployment job and leaves a plain job's empty.
  - Every migration still applies to an empty database.
- **Verification:** store, scheduler and migrate tests pass on PostgreSQL 16.

### U5. Run project, runs list and tasks list

- **Goal:** the SPA can read a project's runs and the task catalogue, and every run says its project.
- **Requirements:** R34, R35, R40, R42; KTD10, KTD15.
- **Dependencies:** none.
- **Files:** `internal/server/api/runs.go`, `internal/server/api/runs_test.go`, `internal/server/store/runs.go`, `internal/server/store/runs_test.go`, `internal/server/api/tasks.go`, `internal/server/api/tasks_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`, `internal/server/tasks/catalog.go`, `internal/server/tasks/catalog_test.go`, `internal/server/cli/serve.go`.
- **Approach:** per KTD10 and KTD15. Both routes join `table()` and the RBAC matrix test.
- **Patterns to follow:** the `page()` cursor helper; `approvals()` for a list handler.
- **Test scenarios:**
  - Run get, queue, cancel and redeploy answers carry `project`.
  - `GET /api/runs?project=web` lists newest first across pages with a cursor, and `pipelineId` narrows it.
  - Without `project` the answer is `400`. An unreadable project is `404`, and a `pipelineId` of another project gives an empty page.
  - A Viewer of `web` reads the list, and a caller with no role in `web` gets `404`.
  - `GET /api/tasks` lists every T1 task once with its version and `builtIn: true`, and no T2 task.
  - A T1 task's `inputs` come back in manifest order with type, required flag, default and options.
- **Verification:** api, store and tasks tests pass, and the matrix test covers both routes.

### U6. Pipelines last run and failing filter

- **Goal:** the Pipelines list shows each pipeline's last run, and the Dashboard can list failing pipelines with their first error.
- **Requirements:** R23, R36, R42; KTD11; AE3.
- **Dependencies:** U4.
- **Files:** `internal/server/api/pipelines.go`, `internal/server/api/pipelines_test.go`, `internal/server/store/pipelines.go`, `internal/server/store/pipelines_test.go`.
- **Approach:** per KTD11. The rule's SQL lives in one store function, and `firstError` reuses `StagesOfRun`, `JobsOfRun`, `DispatchesOfRun` and `StepsOfRun`.
- **Patterns to follow:** `ListPipelines`; the timeline handler's walk over stages, jobs and steps.
- **Test scenarios:**
  - Covers AE3. A failed default-branch run followed by a succeeded redeploy is still failing.
  - A failed run on a feature branch does not count.
  - A canceled newest run is skipped, and the run before it decides.
  - A run stopped by a check (stage `Failed`, jobs `Skipped`) does not count, and a compile failure with no plan does.
  - `SucceededWithIssues` passes.
  - Three failures after a success give `failureStreak` 3 and `failingSince` the oldest of the three.
  - `firstError` names stage, job, step and message for a failing step, has an empty step for a job that failed before any step, and comes from the first diagnostic for a compile failure.
  - A pipeline with a short `default_branch` matches runs on `refs/heads/<name>`.
  - `lastRun` is null for a pipeline with no run.
- **Verification:** api and store tests pass.

### U7. Parameters by branch

- **Goal:** the queue dialog reads a branch's runtime parameters, required ones included.
- **Requirements:** R26, R37, R42; KTD12.
- **Dependencies:** none.
- **Files:** `internal/pipeline/template/params.go`, `internal/pipeline/template/params_test.go`, `internal/server/runs/parameters.go`, `internal/server/runs/parameters_test.go`, `internal/server/api/pipelines.go`, `internal/server/api/pipelines_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`.
- **Approach:** per KTD12. `RootParams` takes the parsed root file and returns declarations with their diagnostics; it never binds values.
- **Patterns to follow:** `Creator.Prepare` (branch resolve and `ErrHost` handling); `queueRun` (diagnostics answer).
- **Test scenarios:**
  - A pipeline with a required `string` parameter, a `number` with `values` and a `boolean` default answers all three, with `required` true only on the first.
  - `displayName` comes back when declared, and the name stands in when it is not.
  - A branch that does not exist answers `422` with the same diagnostic as queueing it.
  - A tag, a commit SHA or `refs/pull/1/head` as `branch` is refused as queueing refuses it.
  - A pipeline id of another project answers `404`, and no fetch runs.
  - A parameter with an unknown type answers `422` naming its line.
  - A host fetch failure answers `502`.
  - A Viewer gets `403`, and a Developer with `runs.queue` gets `200`.
- **Verification:** template, runs and api tests pass.

### U8. Approval eligibility

- **Goal:** each approval tells the caller whether they may decide it, and the approve call agrees.
- **Requirements:** R31, R38, R42; KTD13; AE1.
- **Dependencies:** none.
- **Files:** `internal/server/api/approvals.go`, `internal/server/api/approvals_test.go`, `internal/server/store/approvals.go`, `internal/server/store/approvals_test.go`.
- **Approach:** per KTD13. `decide()` keeps its locks and its race-safe insert, and calls `eligibility` with `decided` false.
- **Execution note:** extract `eligibility` with the existing approval tests passing before adding the fields.
- **Patterns to follow:** `rulesOf`; the existing decide tests.
- **Test scenarios:**
  - Covers AE1. The requester with `releases.approve` sees `canApprove` false with `requester`, and the call answers `409` with the self-approval message.
  - For each other reason (`not_pending` from expiry and from cancel, `no_permission`, `not_approver`, `already_decided`), the list shows it and the approve call answers the mapped status and today's message.
  - An eligible Release Manager sees `canApprove` true, the call succeeds, and the answer carries `canApprove` false with `already_decided`, or `not_pending` when that approval completed it.
  - A manual approval lists a named user who lacks `releases.approve` as able to decide.
- **Verification:** api and store tests pass, including the existing decide tests unchanged.

### U9. What's deployed where

- **Goal:** the Dashboard grid shows the live build per pipeline and environment, and the mixed line after a halted rolling deployment.
- **Requirements:** R24, R39, R42; KTD14; AE2.
- **Dependencies:** U4.
- **Files:** `internal/server/api/deployments.go`, `internal/server/api/deployments_test.go`, `internal/server/store/deployments.go`, `internal/server/store/deployments_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`.
- **Approach:** per KTD14. `liveOf` is a pure function over the targets' builds; the store returns the cells' rows and the referenced runs.
- **Patterns to follow:** `EnvironmentTargets` and the targets snapshot in `scheduler/deploy.go`; the halt rule's Skipped rows.
- **Test scenarios:**
  - Covers AE2. Targets on `.4`, `.3` and `.3` give `live` `.3` and mixed 1 of 3 on `.4`, linked to the `.4` run.
  - Table tests for `liveOf`: all the same; a two-two tie picks the newer; a target with no build counts in `total` only; a single target.
  - A pool deployment to an environment that has resources shows a pool cell.
  - A job that targets two of three tagged resources gives `total` 2.
  - A pool deployment whose job failed keeps the previous live run, and a never-deployed pair has no cell.
  - A redeploy that succeeds becomes live with `redeployOfBuildNumber` set.
  - Environments come back ordered by id, and a deployment to an environment name with no row is left out.
  - Two projects with an environment of the same name each see only their own cells.
  - Two deployment jobs with the same `started_at` are ordered by id.
  - A matrix VM deployment whose two legs target different resources counts both in `total`.
  - A target whose resource was deleted counts in `total` with no build.
  - A rolling deployment whose middle target ends `SucceededWithIssues` shows the new build live with no mixed line.
- **Verification:** api and store tests pass.

### U10. Live log stream

- **Goal:** a running dispatch's log reaches the browser within the 3 s target and resumes with no repeat or gap on any replica.
- **Requirements:** R30, R41, R42; KTD8; AE4.
- **Dependencies:** none.
- **Files:** `internal/server/api/logstream.go`, `internal/server/api/logstream_test.go`, `internal/server/api/logs.go`, `internal/server/store/logs.go`, `internal/server/store/logs_test.go`.
- **Approach:** per KTD8. Tests shorten the tick and the lifetime through unexported variables.
- **Patterns to follow:** the held job poll in `agentapi.go` (`PollStop`); `LogPage` and its cursor.
- **Test scenarios:**
  - Covers AE4. With lines up to `3:41` sent, a reconnect with `Last-Event-ID: 3:41` receives `3:42` next, and no line repeats.
  - `?after=3:41` resumes the same way, and the header wins when both are present.
  - `Last-Event-ID: x` answers `400`.
  - Lines written while the stream is open arrive in order, followed by `step` events and then `end` once the dispatch finishes.
  - A backlog of 450 lines arrives in full before `end`.
  - A caller without read access gets the JSON `404` before any stream byte, and no session gets the JSON `401`.
  - Above the cap the answer is `503`.
  - Cancelling `PollStop` ends the stream, and the lifetime ends it with no `end` event.
  - A silent stream sends a keepalive comment.
  - With the full 1,000-stream cap held by one signed-in user on a test server whose pool has the production default size, an agent heartbeat and a log write each still answer within 1 s, and stream 1,001 answers `503`.
- **Verification:** api and store tests pass, also under the race detector.

### U11. SPA core, shell, sign-in and account

- **Goal:** a user signs in, lands on the right project, finds every screen in the navigation, and sees errors and statuses the same way everywhere.
- **Requirements:** R4 to R6, R14, R16 to R22, R46; KTD4, KTD5; AE6, AE7.
- **Dependencies:** U1, U2, U3.
- **Files:** `web/src/main.jsx`, `web/src/app.jsx`, `web/src/hooks.js`, `web/src/style.css`, `web/src/lib/router.js`, `web/src/lib/api.js`, `web/src/lib/roles.js`, `web/src/lib/status.js`, `web/src/lib/time.js`, `web/src/lib/logs.js`, `web/src/lib/*.test.js`, `web/src/ui/*.jsx`, `web/src/screens/Login.jsx`, `web/src/screens/Account.jsx`, `web/src/screens/NotFound.jsx`.
- **Approach:**
  1. `style.css` implements the U1 tokens, focus rings, the 360 px layout and the reduced-motion rule.
  2. `app.jsx` renders the shell of R17 with the wordmark in one constant, a delegated link handler on the history API, the session bootstrap, the approvals badge (KTD5) and the routes of docs/web-ui.md section 1.
  3. `ui/` gives every screen `Panel` (loading, empty, error per KTD4), `Status` (icon plus label), `Time`, `Dialog`, `Table`, `Diagnostics` and inline SVG `Icon`s.
  4. Login and My account follow R22. A new token's value lives in dialog state only and is gone on close.
  5. `localStorage` holds only `ci.lastProject`, inside try/catch.
- **Execution note:** write each `lib/` module with its `node:test` file first; the screens only render what the modules return.
- **Patterns to follow:** ADR 0021 "Toolchain" and "Polling elsewhere" (router, fetch wrapper, poll hook).
- **Test scenarios:**
  - Covers AE6. `roles.js` gives an Admin who is Viewer in `platform` no `runs.cancel` there and `users.manage` globally.
  - `status.js` maps every section 2 value, plus the manual and fork waits, to a label and icon, and maps each `cannotApproveReason` to its sentence.
  - `time.js` shows "12 min ago" under 7 days and a date beyond, and formats a running duration against a given now.
  - `logs.js` parses `3:41`, rejects `3`, `a:1` and `-1:2`, classes `##[error]` lines, and returns `<img src=x onerror=alert(1)>` unchanged as text.
  - `router.js` matches every route of section 1, `/runs/12` and `/p/web/environments/4`, and sends an unknown path to Not found.
  - `router.js` accepts `/runs/12` as a sign-in `next` and refuses `//x`, `https://x`, `/\x`, `javascript:alert(1)` and `/login`.
  - `api.js`, with a stubbed `fetch`, sends `X-Requested-With: ci` on a GET and a POST. It turns a `422` body into diagnostics, a network failure into status 0, and a `401` into a navigation to `/login?next=`.
- **Verification:** `node --test src/lib/` passes inside `scripts/web.sh build`; U15's login flow covers AE7.

### U12. Dashboard and Approvals inbox

- **Goal:** an approver sees what is failing, waiting and deployed, and decides approvals from a phone.
- **Requirements:** R23, R24, R31; KTD5, KTD14, KTD16; F1, F2, AE1, AE2.
- **Dependencies:** U5, U6, U8, U9, U11.
- **Files:** `web/src/screens/Dashboard.jsx`, `web/src/screens/Approvals.jsx`, `web/src/ui/ApprovalDialog.jsx`, `web/src/ui/DeployedGrid.jsx`.
- **Approach:**
  1. Five panels, each its own `usePoll` and `Panel`; the calls are the Data lines of docs/web-ui.md section 3, with the approvals project filter applied in the browser (TD-81) and pool counts only with a global role (KTD5).
  2. The grid renders the server's cells as they come. Its columns scroll inside the panel at 360 px, and pipeline names stay in place.
  3. One approval dialog, with a comment, serves the panel, the inbox and the stage graph. Reject needs a comment, as the server does.
- **Patterns to follow:** U11's `Panel`, `Status` and `Time`.
- **Test scenarios** (run as U15 browser flows; the decision logic is tested in U8, U9 and U11):
  - The Failing pipelines panel lists `broken` with its first error, and the row opens the failed run.
  - A user with only a project role sees the Agents panel's offline targets and no pool counts, with no error.
  - The inbox Decided tab shows a just-approved card first, and its Pending tab is oldest first.
  - Approve & Release from the inbox, with a comment, removes the card from Pending.
- **Verification:** the U15 flows for these screens pass.

### U13. Pipelines, queue dialog and run page

- **Goal:** an engineer queues a run, follows it live, reads a failure down to its log line, and redeploys an older build.
- **Requirements:** R25 to R30; KTD6, KTD7, KTD12; F2, F3, F4, AE4, AE8.
- **Dependencies:** U5, U6, U7, U8, U10, U11, U12.
- **Files:** `web/src/screens/Pipelines.jsx`, `web/src/screens/Pipeline.jsx`, `web/src/screens/QueueDialog.jsx`, `web/src/screens/Run.jsx`, `web/src/screens/run/Summary.jsx`, `web/src/screens/run/StageGraph.jsx`, `web/src/screens/run/Jobs.jsx`, `web/src/logstream.jsx`, `web/src/ui/RunRef.jsx`.
- **Approach:**
  1. The Pipelines tab sorts and filters in the browser over every page. The Runs tab and pipeline page read `GET /api/runs`.
  2. The queue dialog loads parameters when a branch is chosen, not on each keystroke, because each call fetches from the git host (KTD12). It renders one field per type as section 5 says, keeps input on a `422`, and opens the new run on `201`.
  3. The stage graph lays stages out in `dependsOn` columns. Pending approval lines come from the pending approvals filtered by `runId` in the browser (TD-81).
  4. The dispatch grid groups a VM deployment's dispatches by `batchNo` and target, with hook dispatches under their target.
  5. `logstream.jsx` follows KTD7.
- **Patterns to follow:** U12's approval dialog; U11's `Diagnostics`.
- **Test scenarios** (run as U15 browser flows; the stream protocol is tested in U10 and the line logic in U11):
  - The queue dialog on a pipeline with a required parameter shows the field empty; Queue without it shows the `422` diagnostic and keeps the other inputs.
  - Run new on a finished run opens the dialog with its branch and parameters filled.
  - A running dispatch's log shows Follow on; scrolling up turns it off, and new lines keep arriving below.
  - An error issue's link opens the failed step's log at its `##[error]` line.
  - A running dispatch with no lines yet reads "Waiting for output", and a dropped stream shows "Reconnecting" until lines resume.
  - A succeeded redeploy run shows no Redeploy button and links to its source run.
  - A run page left open stops polling once the run is final.
- **Verification:** the U15 flows for these screens pass.

### U14. Admin screens

- **Goal:** administrators manage environments, agents, tokens, connections, the library, users and the audit log in the browser.
- **Requirements:** R32, R33; KTD5.
- **Dependencies:** U5, U11.
- **Files:** `web/src/screens/Environments.jsx`, `web/src/screens/Environment.jsx`, `web/src/screens/ChecksEditor.jsx`, `web/src/screens/Agents.jsx`, `web/src/screens/RegTokens.jsx`, `web/src/screens/Connections.jsx`, `web/src/screens/Library.jsx`, `web/src/screens/Tasks.jsx`, `web/src/screens/Users.jsx`, `web/src/screens/Audit.jsx`.
- **Approach:** each screen follows docs/web-ui.md sections 8 to 15 within R32 and R33. Every secret field renders "Set" or "Secret" from the API's flags, and no value is ever put in the page. Connection kinds show by their identifiers (R6).
- **Patterns to follow:** U11's `Table`, `Dialog` and `Panel`.
- **Test scenarios** (run as U15 browser flows):
  - A new registration token's value shows once with Copy, and reopening the screen shows no value.
  - A connection shows its secret as "Set" with Replace, and the page source holds no secret value.
  - The checks editor saves an ordered list, and a `422` shows next to the failing check.
  - A Viewer of the project sees the Checks tab read-only and no New environment action.
- **Verification:** the U15 admin flows pass with no console error.

### U15. Browser-test harness and flows

- **Goal:** one command proves the roadmap's UI checks against a real server, database, object store and agents.
- **Requirements:** R43 to R45; KTD17; F1 to F4, AE1, AE2, AE4, AE6, AE7, AE8.
- **Dependencies:** U1 to U14.
- **Files:** `internal/server/cli/web_e2e_test.go`, `scripts/dev.sh`, `scripts/web.sh`, `web/e2e/playwright.config.mjs`, `web/e2e/setup.mjs`, `web/e2e/flows/*.spec.js`.
- **Approach:** per KTD17. Every flow fails on a `console` error, a `pageerror` or a visible Retry panel. The flows also run every scenario listed under U12, U13 and U14, grouped into spec files by screen.
- **Patterns to follow:** `TestApprovalAcceptance`, `TestRedeployAcceptance` and `startAgentWith` in `internal/server/cli`.
- **Test scenarios:**
  - Covers AE7. `newcomer` signs in, sees only "Choose a password", changes it, and lands on a Dashboard.
  - Covers F1 / AE1. At 360 x 740, `relmgr` approves the waiting production stage from the Dashboard panel, the row leaves, and the run's stage shows Running. In the inbox `dev.a` sees "You requested this run".
  - Covers F3 / AE4. The live-log flow queues `slow-log` from the queue dialog and sees lines arrive while the dispatch runs. After a forced reload mid-stream, no line repeats.
  - Covers AE8. A log line holding `<img src=x onerror=alert(1)>` shows as text, and no dialog or console error appears.
  - Covers F4. Redeploy from an older succeeded run opens the new run, whose production stage waits for approval.
  - The Agents screen shows `spare-01` Offline after the control API stops it.
  - Covers F2 / AE3. `broken` appears under Failing pipelines with its first error, and its link opens the step's log.
  - Covers AE2. The deployed-where cell shows the build after a successful deploy, then "Mixed: 1 of 3 targets on" the halted build after `failOn: web-02`.
  - Covers AE6. As `admin`, every navigation screen loads without an error, and a `platform` run shows no Cancel, Redeploy or Run new.
  - With Playwright answering one Dashboard call with `500`, that panel alone shows Retry and the other four render; this one flow expects the Retry panel.
- **Verification:** `scripts/web.sh e2e` passes twice in a row on a clean `bin/`.

### U16. Docs and tech debt

- **Goal:** the docs describe what ships, and every deferral and shortcut is tracked.
- **Requirements:** R15, R47; KTD18.
- **Dependencies:** U1 to U15.
- **Files:** `docs/web-ui.md`, `docs/api/rest.md`, `docs/security.md`, `docs/configuration.md`, `docs/roadmap.md`, `docs/tech-debt.md`, `docs/TRADEMARKS.md`, `docs/adr/0021-web-ui-spa-embed-and-live-logs.md`, `README.md`.
- **Approach:**
  1. `docs/web-ui.md` changes in these places:
     - Section 2 gains the manual and fork wait labels.
     - Section 6 states KTD6's Redeploy rule and error link.
     - Section 7 states KTD16's order.
     - Section 16 lists each shipped shape and each deferred addition with its TD id.
     - Section 18 records how each open item was settled.
  2. `docs/api/rest.md` documents R34 to R41 with the shipped shapes, the differences from section 16, and the settled SSE format, `?after=`, the keepalive, the lifetime and the `503`.
  3. `docs/security.md` gains ADR 0021's four threat rows, plus a note that a visible tab's polling keeps its session alive up to the 7-day limit. `docs/configuration.md` gains the migration 0010 upgrade note from Risks.
  4. `docs/roadmap.md` gets the M14 "Done" summary. `docs/TRADEMARKS.md` names the lockfile lint in place of `license-checker`. ADR 0021 records KTD12's and KTD14's corrections and is marked implemented. `README.md` names `make web` and `scripts/web.sh`.
  5. `docs/tech-debt.md` gains TD-76 to TD-91 (KTD18), moves TD-33 to the resolved table, and updates the M14 remediation row.
- **Test expectation:** none -- documentation; the brand and SPDX tests in `internal/lint` still pass under `make test`.
- **Verification:** every TD id in KTD18 has a register row and a matching `// shortcut: ... (TD-nn)` comment at its location; TD-77 to TD-80, TD-82, TD-84, TD-85 and TD-90 carry theirs in the SPA source.

---

## Verification Contract

| Gate | Command | Applies to |
|---|---|---|
| Format | `MSYS_NO_PATHCONV=1 scripts/dev.sh gofmt -l .` prints nothing | U3 to U10, U15 |
| Modules | `MSYS_NO_PATHCONV=1 scripts/dev.sh go mod tidy -diff` prints nothing (no new Go module) | all units |
| Vet and lint | `MSYS_NO_PATHCONV=1 scripts/dev.sh make lint` | all units |
| Go tests | `scripts/testdb.sh start`, then `MSYS_NO_PATHCONV=1 scripts/dev.sh make test` (includes `internal/lint`) | all units |
| Race | `MSYS_NO_PATHCONV=1 scripts/dev.sh go test -race ./internal/server/api ./internal/server/store ./web` | U3, U8, U10 |
| Cross | `MSYS_NO_PATHCONV=1 scripts/dev.sh make cross` | all units |
| Node-free build | with `web/dist` holding only `.gitkeep`, the Go tests pass and the placeholder test covers AE5 | U3 |
| SPA build and self-checks | `scripts/web.sh build` (runs `node --test src/lib/` first) | U2, U11 to U14 |
| Browser flows | `scripts/web.sh e2e` | U15 |
| Image | `docker build -f deploy/server.Dockerfile .` succeeds | U2 |
| Clean tree | `git status --ignored` shows no `web/node_modules`, and no Docker volume or data folder outside `bin/` | all units |

---

## Definition of Done

- Every unit's test scenarios exist and pass, and every gate above is green.
- The browser flows of U15 pass, and no flow finds a secret value, a console error or a Retry panel.
- Each shortcut has a `// shortcut: <limit>, <when to upgrade> (TD-nn)` comment and a `docs/tech-debt.md` row for TD-76 to TD-91, and TD-33 is resolved.
- No third-party CI product name appears outside docs/migration/ and `internal/server/gitprovider/kinds.go`, and the UI never names the product behind `ms-git-repos`.
- No dead or experimental code from abandoned approaches remains in the diff.
- `ce-simplify-code` and `ce-code-review` ran and their accepted findings are applied; then M14 is committed and pushed to `origin main` (user-directed).

---

## Execution notes

Decisions taken during U1 to U15 that settle what the plan left open or change it. The docs carry each one: web-ui.md, api/rest.md, ADR 0021 "As built", configuration.md and tech-debt.md.

- **Design (U1).** The design plan is docs/web-ui.md section 19, numbered last so sections 1 to 18 keep their numbers. System font stacks only; light theme only.
- **Toolchain (U2).** `npm ci --ignore-scripts && npm run build` in `scripts/web.sh build` and the Dockerfile; `build` runs `node --test 'src/lib/*.test.js'` then `node build.mjs`. No cache volume, so every build fetches from the registry and needs network access. `scripts/web.sh` is recorded executable.
- **Serving (U3).** The outer mux mounts the API at `/api/`; non-API paths answer the SPA. The placeholder says "The web UI was not built. Run `make web`, which builds it in Docker, then rebuild the server."
- **Migration (U4).** The migration sets `lock_timeout = '10s'`, so a busy table fails the start instead of queueing every reader; the upgrade note in docs/configuration.md says so.
- **Runs and tasks (U5).** `GET /api/runs` without a role anywhere is `403`, with a role elsewhere `404`, and an invalid `pipelineId` is `400`. `GET /api/tasks` items add `inputs` (name, type, required, default, options) for the Tasks detail; `options` is `null` when the manifest has none, and `versions` holds one version.
- **Failing (U6).** Each `failing=true` item also carries `failedRun`, because under AE3 `lastRun` is the later redeploy. `firstError` order: stages in plan order, instances in creation order, then step issues, dispatch issues, instance issues. `failingSince` is the earliest `finished_at` in the streak. A value of `failing` other than `true` returns the plain list.
- **Parameters (U7).** `branch` takes a short name or a full ref, empty means the default branch, and the answer gives the full ref. `default` is `null` only for a required parameter; scalars are strings. The root file is read from the mirror after the fetch, not through the session reader. A default is not type-checked there (queueing still checks it). `compiler.Value` was exported so the conversion matches the Plan's.
- **Eligibility (U8).** `cannotApproveReason` is left out when `canApprove` is `true`. The decision answers read `not_pending` when the decision closed the approval, else `already_decided`.
- **Deployed where (U9).** A pipeline with a started deployment job always has an item, and its cells may be `{}`. A deployment job counts as started when `run_jobs.started_at` is set. The mixed line names the newest other build by run id. The cell shows no branch.
- **SSE (U10).** The `step` payload adds `name` and is sent on the first poll and on change, with no `id`. The `400` and `503` messages are fixed strings; the cap counter is per process. Measured at the full cap from one session: heartbeat at most 11 ms, log write at most 14 ms (20 ms under `-race`).
- **SPA (U11 to U14).** `roles.js` keeps the six global-only permissions itself, because `GET /api/roles` does not expose them. Dates read "15 Oct 2026". Every list the SPA reads follows `nextCursor` to the last page (200 items a request), so no list is capped. The Dashboard's Agents link opens Pools and agents filtered by pool name, the filter `GET /api/agents` takes. Cancel and Redeploy act without a confirmation dialog. Required parameters carry no HTML `required`, so Queue reaches the server's `422`. Connections always show "Set" for credentials, because the API has no flag for it. Implicit `__default` stage and job names are left out of error paths and read "Default" on the track and in the jobs tree. Below 640px the deployed-where grid stacks each pipeline's environments, so production is never off screen on a phone.
- **Browser tests (U15).** Chromium accepted the `Secure` `__Host-` cookie on `http://localhost`, so ADR 0021's TLS-proxy fallback was not needed. `dev.a` is a Release Manager in `web`, because the `requester` reason needs `releases.approve`. `scripts/web.sh e2e flows/<file>` runs one spec; output lands in `bin/web-e2e/`. The fixture ignores exactly one console error: the `401` of `GET /api/me` while signed out. The seeded `inbox` and `dash-approve` pipelines build, deploy to staging, then to production, and the rolling ones build first, so the run page shows a drawn track. Deviation: U12's scenario "the Decided tab shows a just-approved card first" cannot hold, because `GET /api/approvals` lists newest request first and items carry no decision time (KTD16); the flow asserts the card is under Decided as Approved instead.
