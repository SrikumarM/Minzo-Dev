---
title: M14b UI redesign, configurable roles, robot tokens, audit chain, guide and run history - Plan
type: feat
date: 2026-10-23
topic: ui-redesign-rbac-robots-audit
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# M14b UI redesign, configurable roles, robot tokens, audit chain, guide and run history - Plan

## Goal Capsule

- **Objective:** After M14b, an operator works in a web UI that reads as a current product, controls exactly who can see and do what through roles they define (including an "Own" scope that limits a user to their own items), lets autoscaled agents register with long-lived robot tokens under explicit guard rails, can prove the audit log has not been edited, finds every task's documentation in an in-app Guide, reads pipeline run history by pipeline, folder, stage and branch, decides approvals on the run they hold up, and sees each environment's deployments and checks on its own page.
- **Product authority:** the user's request of 2026-10-23 (quoted in Sources), relayed by the coordinator with five numbered interpretations plus the Guide (requirement 5), run-history (requirement 6) and approvals-on-the-run-page with environment pages (requirement 7) additions. The coordinator's interpretations are directives; each one this plan settles is recorded under Key Decisions with its source. The milestone runs headless: no question went to the user.
- **Means:** the mechanisms of ADR 0022, built in one migration, one RBAC core, then parallel per-area backend and screen units (KTD1, KTD2, KTD3).
- **Authority hierarchy:** the Requirements (R-IDs) win on product behavior; ADR 0022 and the KTDs below win on mechanism; a unit's Approach overrides neither.
- **Open blockers:** none. The planning questions are resolved. Outstanding Questions lists four open product questions; none blocks, and each has a default.
- **Execution profile:** Deep, 15 units in five waves (see Sequencing). Go builds and tests run only through `MSYS_NO_PATHCONV=1 scripts/dev.sh ...` in `golang:1.27`; JavaScript runs only through `scripts/web.sh build|e2e`.
- **Stop conditions:** stop and report, without working around it, when the migration equivalence test shows an access change R32 does not explain, when any change would need a new Go module, a new npm package, a font file or a CSP change, or when an ADR 0022 mechanism proves infeasible.
- **Who finishes and ships:** `ce-work` executes every unit and runs the Verification Contract. After U15 passes, the work is committed and pushed to `origin main`, as the user directed.

---

## Product Contract

### Summary

M14b rebuilds the SPA as an app-shell product UI with icon navigation, page headers, toolbars, side sheets and toasts, under a new design plan. It replaces the four fixed roles with user-defined roles built from a complete permission catalogue, each grant scoped to all items or to the user's own. It splits registration into expiring Tokens and never-expiring Robots, seals the audit log into a SHA-256 hash chain with a verify command and UI indicator, adds a Guide that renders every task page and four authoring references, and adds folder, stage, branch and analytics views of pipeline run history. Approvals move from their own menu onto the run page, and each environment gets a page with its deployment history and its ordered checks.

### Problem Frame

M14 shipped the first web UI on 2026-10-23. The user's verdict is that it "looks based old form filling": screens are stacks of panels with rows of plain buttons (Users and roles shows Edit, Reset password and API tokens as three bordered buttons on every row), creation happens in long dialogs with free-text fields, and nothing in the shell has an icon, a search box or a toolbar (`bin/m14-shots/users-and-roles-1280.png`, `bin/m14-shots/dashboard-1280.png`).

The token form makes the cost concrete. Allowed pools and environments are typed as comma lists (`web/src/screens/RegTokens.jsx:132-137`), so a typo creates a token for a pool that does not exist. Expiry is required and capped at 365 days in the handler and the schema (`internal/server/api/regtokens.go:95-96`, `migrations/0002_agents.sql:26`). The user runs agents in autoscaling groups behind the server: each new VM registers itself, so a token that expires stops scale-out until someone re-issues it and rebuilds the VM image or its secret.

Access control is fixed at four seeded roles and fifteen coarse permissions (`migrations/0001_init.sql:96-132`, docs/rbac.md). The matrix is loaded once at start and no route edits it (`internal/server/cli/serve.go:85`, `internal/server/rbac/permissions.go:51-53`). An admin cannot create a role, cannot narrow a role to some screens, and cannot give a user access to only the things that user started. The SPA shows the whole Admin group to every user (`web/src/app.jsx:276-279`) and keeps its own copy of the global-only list (`web/src/lib/roles.js:7-8`). Nothing stops an admin from disabling or demoting the last enabled global Admin through the API (claim verifier finding on `internal/server/api/users.go:155-219`).

The audit log is a plain table: no sequence, no hash, nothing that shows a deleted or edited row (`migrations/0001_init.sql:83-94`).

Task documentation exists for 167 tasks in `docs/tasks/`, but the Tasks screen shows only the 20 installed tasks' input tables and does not link to any page (docs/web-ui.md section 13). Pipeline history is a flat Runs tab: there are no folders, the commit message is missing (TD-77), there is no stage strip (TD-76), and no view groups runs by stage or branch.

Approving a production release takes the user away from the run: the Approvals inbox is a separate menu, and the run page's stage graph only links to it (docs/web-ui.md sections 6 and 7). The user's words: "prod/dev release permission on same page no need separate menu". The Environments list shows only names and resource counts, and an environment has no deployment history at all (TD-82).

### Actors

- A1. Platform admin: holds the built-in Admin role; defines roles, manages users, creates tokens and robots, verifies the audit chain.
- A2. Team member: holds User or a custom role; creates and runs pipelines, reads history.
- A3. Restricted member: holds the Own role in a project; sees and acts only on items related to them.
- A4. Reader: holds Viewer; reads everything their assignment covers and changes nothing.
- A5. Autoscaled agent: a VM that registers itself with a robot token at boot, with no human present.
- A6. Server sealer: the background job, run by one replica at a time, that chains new audit rows.
- A7. Auditor: anyone with `audit.verify`; checks the chain on screen or with the CLI against an exported head.

### Key Decisions

- **All seven areas ship as one milestone.** The coherent-work gate found seven independently plannable areas; the coordinator directed them into one milestone M14b, and the redesign is the surface every other area's screens are built on. Governs R1-R92. (Source: coordinator directive.)
- **The redesign keeps React and react-dom as the only runtime dependencies, with house CSS and house inline SVG icons.** ADR 0021 KTD "Runtime dependencies are react and react-dom only" stands; no docs allow a component, CSS or icon library, and every candidate icon set would be a new runtime dependency. Governs R1, R5. (Source: docs/adr/0021-web-ui-spa-embed-and-live-logs.md, Decision > Toolchain.)
- **System fonts only.** The licence rule allows Apache-2.0, MIT, BSD and ISC for fonts as well as code, which excludes most UI faces (OFL). Where the frontend-design and taste-skill guidance asks for a loaded or "dealt" typeface, the licence rule wins. Governs R2. (Source: docs/web-ui.md section 19 Type; docs/adr/0021 Context.)
- **The taste-skill app-screen rules apply as design rules, not as tools.** Its draw, lint and inspect scripts run on Node and would run on the host, which the repo forbids, and its asset files have no licence check; the plan adopts the rules (colour on data, flat surfaces, tables as rules and alignment, labelled sidebar, honest states) and checks them with the existing Playwright screenshots in the pinned image. Governs R3, R9. (Source: taste-skill app-screens.md section 14; constraint "JS only in the pinned Docker images".)
- **Light and dark themes follow the system setting.** A modern UI is expected to honour the OS theme, and tokens make it a second set of values rather than second styles. Both themes meet the R8 floor. Governs R4, R8.
- **Roles are sets of permission grants, and each grant on an ownable area carries a scope of All or Own.** This one model covers custom roles and the user's "Own" role: Own is not a special case in the checker, only a built-in role whose grants are scoped Own. Governs R14-R20, R24-R27.
- **Built-in roles are Admin, User, Viewer and Own; Release Manager and Developer survive as ordinary editable roles.** The user named "Admin, users, viewer, own"; keeping the two old role ids means no user gains or loses access on upgrade and every `approverRoles` entry keeps resolving. "User" (the user wrote "users") is the everyday team member and gets Developer's grants, so the docs/rbac.md separation rule (a developer cannot approve a production release) still holds by default. Governs R21-R23, R30.
- **Admin is locked; the other built-ins are editable and deletable.** The user asked for roles that are "not hardcode completely user configurable"; Admin stays fixed so the platform cannot be locked out by a role edit, and the bootstrap-admin recovery path stays. Governs R22, R28, R29.
- **No-escalation rule.** A user can grant, through a role edit or an assignment, only permissions they hold themselves at the same or wider scope. Without it, `users.edit` or `roles.edit` would be a path to Admin. Governs R27, R28.
- **Robot tokens reuse the registration path and the `rt_` prefix.** The agent's `configure` command passes the token through with no prefix check and the server checks only `rt_` (`internal/server/api/agentapi.go:106`, `internal/agent/cli/configure.go`), so autoscaling images need no agent change. Governs R33.
- **A robot can re-register only agent names it registered itself.** A never-expiring token makes the existing "agent name taken over" risk (docs/security.md threat model) permanent; binding re-registration to the registering robot closes it for robots. Governs R37.
- **Robots cannot auto-create pools.** An autoscaler registers into pools that exist; auto-create on a token that never expires would let a leaked value create pools forever. Governs R34.
- **Robot rotation is immediate, with no overlap window.** Agents already registered keep their own `cas_` secrets, so rotation only affects VMs not yet booted; an overlap window adds state and a second live secret for a case the user did not raise. Governs R36.
- **The audit chain is sealed by a background sealer, not at insert time.** Sealing at insert would hold one cross-replica lock from each audited action until its transaction commits and risks deadlocks with handlers that audit mid-transaction. A sealer on the existing leader lock chains committed rows in the order it first sees them, needs no change to any audit writer, the raw insert in `internal/server/store/approvals.go:177` included, and backfills existing rows with the same code. The cost is a sealing lag of about a second, during which a row is unchained; a database writer able to edit that row can rewrite the whole chain anyway (R46). Governs R40-R44. (Coordinator item 4 allowed "a lock or sequence"; this picks the sequence assigned under the leader lock.)
- **Chain anchoring in v1 is a logged head hash plus a verify-against-anchor option, not signing.** It is the cheapest mitigation that a database superuser cannot reach. HMAC with a key kept outside the database is deferred (Scope Boundaries). Governs R46, R47.
- **The Guide is served by the server, not built into the SPA bundle.** `scripts/web.sh` sends only `web/` into the build container (`scripts/web.sh:25-28`), so the build cannot read `docs/`, and each task's availability comes from the server's task catalogue anyway. The server embeds the doc pages at compile time and returns each page as a tree of blocks that the SPA renders as React elements: no HTML string reaches the browser and the CSP stays unchanged. Governs R54-R58.
- **The Guide includes the task catalogue and four authoring references.** The coordinator named docs/yaml-reference.md, docs/expressions.md, docs/variables.md and docs/logging-commands.md; the same mechanism makes them free. Operator documents (security, runbooks, rbac) stay in the repository because they describe server operation, not pipeline authoring. Governs R55.
- **In-run reruns are cut from M14b.** "Rerun failed jobs", "Rerun all jobs" and "Rerun just this stage" need run, stage and job attempts that the scheduler does not have: a completed run would reopen, its posted git status and deployment records would change, its artifact names would collide, and its approval gates would need a second pass. docs/web-ui.md section 17 already lists rerun as not in v1. The stage card shows no rerun control rather than a disabled one; "Run new" and "Redeploy" remain. Governs R72. (Coordinator item 6 allowed "cut it explicitly with the reason".)
- **Pipeline folders are a single path field on the pipeline, set at creation and changed by a Move action.** Without Move, every existing pipeline would sit at the root forever, because there is no pipeline edit (TD-79). Governs R63, R64.
- **Approvals are decided on the run page; the Approvals menu and inbox screen go.** The user asked for release approval "on same page no need separate menu". The approve and reject API and its single eligibility function stay as they are, so `canApprove` and the decision cannot disagree. Governs R81-R86.
- **The pending-approval count moves to the Dashboard item and panel.** The inbox badge was the product's only notification (docs/web-ui.md section 17, TD-11); dropping it with the menu would let approvals expire unseen, so the count stays visible. Governs R85.
- **The approvals list gains a run filter.** The run page must show this run's pending and decided approvals; today the browser filters every page of approvals client-side (TD-81), which has no bound once decided history is included. Governs R84.
- **The environment page keeps its Resources tab beside the two new tabs.** Tag edit and remove already exist there and rolling deployments need them; the coordinator excluded only "Add resource", which does not exist. Governs R90.
- **The commit message is stored on each run.** Run creation already reads the commit's first line (`internal/server/runs/create.go:153`); storing it resolves TD-77 and existing runs are backfilled from their display name where it carries the message. Governs R66.

### Requirements

**Visual redesign (all screens)**

- R1. Before any markup, docs/web-ui.md section 19 is rewritten as a new design plan (brief, idea, colour, type, layout, principles) following the frontend-design process, and reviewed against the generic-default tells listed in that skill and in taste-skill app-screens.md section 14; the review records what was revised and why.
- R2. Type uses system font stacks only; no font file loads.
- R3. The shell is a labelled left sidebar with a 16px outline icon per item, sentence-case group labels, the product mark and name at the top, the project switcher in the sidebar or top bar, and the user row with My account and Sign out at the bottom; below 900px the sidebar folds behind a menu button.
- R4. Colour, spacing, radius and type are tokens defined once, with a light and a dark value set chosen by `prefers-color-scheme`.
- R5. Icons are house-drawn inline SVG; no runtime dependency beyond react and react-dom is added, and the build adds no inline script or style, so the CSP in `web/embed.go` is unchanged.
- R6. Every screen uses the same parts: a page header with the title and the screen's primary action; a toolbar with search and filters above each list; tables with right-aligned numeric columns and one row action plus an overflow menu instead of a row of buttons; status chips that pair a shape and label with colour; create and edit forms in a side sheet (a full-screen sheet below 640px); confirmations naming the object; toasts for completed actions; empty states that say what to do next.
- R7. Choice inputs use controls fed by the API (searchable single and multi-select) wherever the value is an existing object: pools, environments, projects, roles, users, connections, pipelines and folders.
- R8. The quality floor holds in both themes: usable at 360px with no horizontal page scroll, visible keyboard focus, `prefers-reduced-motion` respected, WCAG 2.2 AA contrast (4.5:1 text, 3:1 icons, control edges and focus rings), and sentence case everywhere.
- R9. Every screen in the redesigned SPA, including the new ones in R10, has Playwright screenshots at 1280px and 360px in both themes, made in the pinned Playwright image.

**Navigation and screens**

- R10. The sidebar holds these menus and screens:

| Group | Screen | Scope |
|---|---|---|
| (top) | Dashboard (with the approvals waiting for the user) | Project; its approvals panel covers every project the user can read |
| Delivery | Pipelines (tabs Recent, All, Runs), pipeline page, run page (with approvals) | Project |
| Delivery | Environments, environment page (tabs Deployments, Approvals and checks, Resources) | Project |
| Agents | Pools and agents | Global |
| Agents | Tokens | Global |
| Agents | Robots | Global |
| Project settings | Connections | Project |
| Project settings | Library (variable groups, secure files) | Project |
| Administration | Users | Global |
| Administration | Roles | Global |
| Administration | Projects | Global |
| Administration | Audit log | Global |
| Administration | Tasks | Global |
| (bottom) | Guide | Any role |
| (bottom) | My account | Signed-in user |

- R11. A menu item shows only when the user holds that screen's view permission somewhere it applies; a group with no visible item is hidden; a hidden action is never the only guard, because the server checks every call (docs/web-ui.md "Permissions in the UI" rule 4 stands).
- R12. The SPA reads the permission catalogue and the user's effective grants from the API and keeps no copy of the global-only list.
- R13. Projects move from the Users screen to their own Projects screen (list, create).

**Roles and permissions**

- R14. A role is a name, an immutable identifier, an optional description and a set of grants; a grant names one permission from the catalogue and, when the permission's area is ownable, a scope of All or Own.
- R15. The permission catalogue is fixed by the product, served by the API, and grouped by menu and screen; each permission says whether it is global-only (judged on the global assignment), project-scoped, or judged on any assignment, and whether it is ownable.
- R16. The catalogue covers every screen and every action of R10, and every route of the user API maps to exactly one catalogue permission, to "signed-in user", or to "public" (login only):

| Area | Permissions (ownable areas marked with \*) | Judged |
|---|---|---|
| Dashboard\* | `dashboard.view` | Project |
| Pipelines\* | `pipelines.view`, `pipelines.create`, `pipelines.move` | Project |
| Runs\* | `runs.view` covers the run page, timeline, logs, runs lists and current deployments; `runs.queue` covers queueing and the parameters read; `runs.cancel`, `runs.redeploy`, `runs.authorize`, `runs.stage.start` | Project |
| Approvals\* (no menu: the run page banner and review panel, and the Dashboard panel) | `approvals.view`, `approvals.decide` (`approvals.decide` is not ownable; the approval rules decide) | Project |
| Environments\* | `environments.view`, `environments.create`, `environments.checks.edit`, `environments.resources.edit` | Project |
| Connections\* | `connections.view`, `connections.create`, `connections.edit`, `connections.delete` | Project |
| Library\* | `variablegroups.view`, `variablegroups.create`, `variablegroups.edit`, `variablegroups.delete`, `securefiles.view`, `securefiles.upload`, `securefiles.delete` | Project |
| Pools | `pools.view`, `pools.create` | Global |
| Agents\* | `agents.view`, `agents.edit`, `agents.delete` | Global |
| Tokens\* | `regtokens.view`, `regtokens.create`, `regtokens.revoke` (`regtokens.create` is not ownable: a token takes over any agent name in its pools) | Global |
| Robots\* | `robots.view`, `robots.create`, `robots.rotate`, `robots.revoke` (`robots.create` is not ownable, as `regtokens.create`) | Global |
| Tasks | `tasks.view`, `tasks.import` (kept for the post-v1 importer) | Global |
| Guide | `guide.view` | Any assignment |
| Users\* | `users.view`, `users.create`, `users.edit` (profile and assignments), `users.disable`, `users.resetpassword`, `users.tokens` (list and revoke another user's API tokens) | Global |
| Roles | `roles.view`, `roles.create`, `roles.edit`, `roles.delete` | Global |
| Projects | `projects.view`, `projects.create` | Global |
| Audit log\* | `audit.view`, `audit.verify` | Global |

- R17. My account (own password, own API tokens), the project picker, `GET /api/me` and the catalogue read need only a signed-in user, so no role edit can stop a user from changing their own password.
- R18. "Own" means, per ownable area:

| Area | An item is the user's own when |
|---|---|
| Pipelines | the user created the pipeline |
| Runs, their timeline, logs and deployments | the user requested the run, or the run belongs to a pipeline the user owns |
| Approvals | the user requested the approval's run, or the user is named in the approval's approver list (`approverUsers`, ManualApproval `approvers`) or holds a role named in `approverRoles` |
| Dashboard | every panel shows only the user's own pipelines, runs and approvals by the rows above |
| Environments, connections, variable groups | the user created it |
| Secure files | the user uploaded it |
| Agents | the agent was registered by a token or robot the user created |
| Tokens, robots | the user created it |
| Users | the user's own account |
| Audit log | rows whose actor is the user |
| `runs.queue` with Own | queueing a pipeline the user owns |

- R19. Items created before M14b get an owner where the audit log recorded the creating actor (`pipeline.create`, `environment.create`, `connection.create`, `variablegroup.create`, `agent.register` via the token's creator); items with no recorded creator have no owner and are visible under Own to no one.
- R20. An item outside a user's Own scope behaves as if it did not exist: lists omit it server-side, and a direct read or action returns `404`; an item the user can view but whose action they hold only at Own scope, and do not own, returns `403`.
- R21. The built-in roles and their default grants are:

| Role | Default grants |
|---|---|
| Admin (`admin`) | Every catalogue permission at All, including permissions added by later releases; not editable, not deletable |
| User (`user`) | Every `.view` permission at All except `regtokens.view` and `robots.view`, plus `audit.verify`, `pipelines.create`, `pipelines.move`, `runs.queue`, `runs.cancel`, `runs.authorize`, `runs.stage.start` |
| Viewer (`viewer`) | Every `.view` permission at All except `regtokens.view` and `robots.view`, plus `audit.verify` |
| Own (`own`) | `dashboard.view`, `pipelines.view`, `pipelines.move`, `runs.view`, `runs.queue`, `runs.cancel`, `runs.stage.start`, `approvals.view`, all at Own; `pipelines.create`; `tasks.view`; `guide.view` |

- R22. User, Viewer and Own are editable and deletable like custom roles; Admin is neither, and the Roles screen says why.
- R23. Roles can be created from scratch or cloned from any role, edited and deleted; the role editor shows the catalogue as menus, screens and actions with a scope choice per ownable grant, and a summary of what the role can reach.
- R24. A user keeps at most one global assignment and one assignment per project; inside a project the project assignment replaces the global one except for global-only permissions (the docs/rbac.md override rule stands).
- R25. A role change or assignment change applies from the affected users' next request on every replica.
- R26. A role cannot be deleted while any user holds it or any environment check names it in `approverRoles`; the refusal names each user and check.
- R27. A user can create or edit a role only with grants they hold themselves at the same or wider scope (an edit also needs every grant the role holds before it), and can assign a role only if they hold all of its grants; Admin satisfies both. A user who does not hold Admin cannot add, change or remove their own assignments, so no one can make themselves an approver; nor can they create a user with, or assign, a role that an approval check's `approverRoles` names, or reset the password of or disable a user who holds one, unless they hold that role in the same project or globally (`403 approver_role`).
- R28. The API refuses to disable, demote or remove the last enabled user who holds Admin in a global assignment; `ci-server bootstrap-admin` and its `--force` recovery keep working as today.
- R29. Users can be created, edited (display name, email, assignments), disabled, enabled and given a password reset; there is still no user delete, so audit actors keep resolving.
- R30. Approval checks' `approverRoles` accept any role identifier, built-in or custom, and are validated when the checks are saved.
- R31. Role and assignment changes are audited: `role.create`, `role.update` (old and new grants), `role.delete`, and the existing `role.assign` and `role.revoke`.
- R32. The migration maps every seeded permission to catalogue permissions, adds the User and Own roles, keeps `admin`, `release_manager`, `developer` and `viewer` with their identifiers, and gives each existing role exactly the access it had before:

| Old permission | New permissions (All scope) |
|---|---|
| `*.read` | every `.view` permission except `regtokens.view`, `robots.view`; plus `audit.verify` |
| `users.manage` | `users.create`, `users.edit`, `users.disable`, `users.resetpassword`, `users.tokens`, `roles.create`, `roles.edit`, `roles.delete` |
| `projects.manage` | `projects.create` |
| `connections.manage` | `connections.create`, `connections.edit`, `connections.delete` |
| `secrets.manage` | `variablegroups.create`, `variablegroups.edit`, `variablegroups.delete`, `securefiles.upload`, `securefiles.delete` |
| `tasks.import` | `tasks.import` |
| `pools.manage` | `pools.create` |
| `agents.manage` | `agents.edit`, `agents.delete` |
| `regtokens.manage` | `regtokens.view`, `regtokens.create`, `regtokens.revoke`, `robots.view`, `robots.create`, `robots.rotate`, `robots.revoke` |
| `environments.manage` | `environments.create`, `environments.checks.edit`, `environments.resources.edit` |
| `pipelines.manage` | `pipelines.create`, `pipelines.move` |
| `runs.queue` | `runs.queue`, `runs.authorize`, `runs.stage.start` |
| `runs.cancel` | `runs.cancel` |
| `releases.approve` | `approvals.decide` |
| `runs.redeploy` | `runs.redeploy` |

**Tokens and robots**

- R33. Tokens and Robots are separate screens; both create `rt_` values shown once, register agents through the existing `ci-agent configure --token`, and are stored only as SHA-256.
- R34. The create forms pick allowed pools from a searchable multi-select fed by the pools list (at least one required) and allowed environments from a searchable multi-select of `project/environment` entries fed by the environments list; neither accepts typed free text. Auto-create is offered on Tokens only.
- R35. A Token keeps an expiry in days, 1 to 365 (default 7), and an optional max uses; the 365-day cap stays.
- R36. A Robot never expires, has unlimited uses unless a max is set, and supports Rotate, which issues a new value for the same robot and stops the old value at once, and Revoke, which is permanent.
- R37. A robot can re-register an existing agent name only if that agent was registered by the same robot; other re-registrations with a robot are refused with the same `401` text as an unknown token, and logged with name, pool and client address.
- R38. Each robot shows its allowed pools and environments, hold-until-enabled setting, uses, last used time, created by and created at, and lists the agents it registered.
- R39. The Robots screen and the robot create sheet show a warning: a robot token never expires, anyone holding it can register agents into its pools until it is revoked or rotated, and it belongs in the autoscaler's secret store, not in a VM image; `robot.create`, `robot.rotate`, `robot.revoke` and every registration through a robot are audited with the robot's id and name.

**Audit log chain**

- R40. Every audit row gets a sequence number, the previous row's hash and its own hash, where hash = SHA-256(previous hash bytes followed by the row's canonical bytes) and the first row's previous hash is 32 zero bytes.
- R41. The canonical bytes are compact JSON of the fields sequence, id, at, actor user id, action, target type, target id and data, in that fixed order. `at` is UTC in RFC 3339 with microseconds, a missing actor is null, object keys inside data are sorted, numbers are written as stored, and the hash covers the data as redacted.
- R42. One sealer at a time, on the replica that holds the leader lock, seals committed unsealed rows in the order it reads them, about once a second; the sequence is gap-free.
- R43. Rows written before M14b are sealed by the same sealer in id order on its first pass after the upgrade.
- R44. The database refuses UPDATE and DELETE on audit rows, except the sealer's one-time write of the chain fields on an unsealed row.
- R45. Verification is available as `ci-server audit verify` and as an API call needing `audit.verify`; it walks the whole chain and reports either "verified" with the sealed count and head (sequence, hash, time) or the first break with its sequence, row id and kind (hash mismatch, previous-hash mismatch, sequence gap), plus the count and age of unsealed rows.
- R46. The sealer writes the head (sequence and hash) to the server log every hour, and both verify forms accept an anchor (sequence and hash taken from such a log line or an earlier verify) and fail when the chain no longer contains it. Only a verify without an anchor updates the stored chain state, so a made-up anchor cannot mark it broken.
- R47. docs/security.md states the limit plainly: a database superuser can rewrite the whole chain, the chain then verifies on its own, and only a comparison with an anchor kept outside the database detects it; the operator checklist gains "keep the hourly audit head lines in your log store and verify against one after any database restore".
- R48. The Audit log screen shows the chain state in its header: verified (with the count and head, and when it was checked), broken (with a link to the first broken row), or not yet checked; a Verify action runs the check on demand.

**Guide**

- R49. Guide is a top-level sidebar item for any user with `guide.view`; its home lists every task page in `docs/tasks/` (167 today) and the four authoring references.
- R50. The task list groups by category (Utility, Build, Deploy, and the README's other categories) and can be filtered by tier and availability and searched by name and purpose.
- R51. Each task shows a status: "Available" when the server has its manifest, or "Not in v1" with the README's tier meaning (T2 after the v1 core, T3 backlog, Cloud provider-pluggable, Svc needs a platform service, Gated needs `allowRemoteLoginTasks`, Dep deprecated at the source).
- R52. A page renders headings, paragraphs, lists, tables, inline code, emphasis, links and code blocks; links to another Guide page open it in the Guide, and links to pages outside the Guide (for example the migration task map, tech-debt rows) render as plain text.
- R53. The admin Tasks screen keeps only the installed-task table (name, versions, built-in or plugin, availability) with each row linking to its Guide page; the input detail moves to the Guide.
- R54. Pages reach the browser as structured blocks, never as an HTML string, and every text node renders as React text.
- R55. The Guide's page set is exactly `docs/tasks/*.md` plus docs/yaml-reference.md, docs/expressions.md, docs/variables.md and docs/logging-commands.md; nothing under `docs/migration/` is included, so the Guide carries no text the brand lint would refuse.
- R56. A test parses every page in R55 without error and asserts the task page count equals the number of `docs/tasks/*.md` files other than README.md.
- R57. A new or changed doc page reaches the Guide with the next server build, with no separate copy step.
- R58. The Guide is read-only and needs no project.

**Pipeline run history**

- R59. The Pipelines screen has three tabs: Recent, All and Runs, with one filter box that filters pipelines by name on Recent and All.
- R60. Recent lists pipelines that have runs, newest run first: status icon, pipeline name with its folder path beneath, the last run as "build number and commit message", its trigger reason, requester and branch, and on the right "time ago" and duration.
- R61. All shows a folder tree with collapsible folders and subfolders; each pipeline row shows its status icon, name and last run ("build number and commit message"), or "No runs yet".
- R62. Runs is the existing project runs list, restyled, with the commit message and stage strip of R67.
- R63. A pipeline has an optional folder path (segments separated by `/`), set in the New pipeline sheet with a folder picker that also accepts a new path.
- R64. A Move action on the pipeline page changes the folder path, needs `pipelines.move`, and is audited as `pipeline.update` with the old and new path; no other pipeline field becomes editable (TD-79 stands).
- R65. The pipeline page has a back arrow, the name, the folder path, and "Run pipeline" as its primary action opening the existing queue dialog.
- R66. Each run stores the first line of its commit message; runs created before M14b get it from their display name when it carries the message, and otherwise show none.
- R67. The pipeline page's Runs tab lists runs newest first: result icon, "build number and commit message", trigger reason, requester, branch and short commit, a row of stage status marks in stage order, and date and duration.
- R68. The Stages tab lists one row per stage name of the pipeline: its latest result, the run that last ran it, that run's requester and branch, the stage's start time and elapsed time, taken from the pipeline's latest 50 runs; a stage not run in those shows "Not run in the last 50 runs".
- R69. The Branches tab lists each branch that has runs with its latest run (result, build number and commit message, requester, time and duration), newest first, from the server, not from loaded pages.
- R70. The Analytics tab shows pass rate (Succeeded and SucceededWithIssues over completed runs) and average duration of the latest 50 completed runs, each with the number of runs it covers.
- R71. The run page's stage graph draws stages left to right in dependency columns joined by lines; each card shows status, "n of m jobs completed" or "Failed", duration, the stage's artifact count, and its approvals as "n of m approved" when the stage had approvals; a card expands to list its jobs with result and duration.
- R72. Stage cards carry no rerun control; the run header keeps Cancel, Redeploy and Run new as today.
- R73. The run page has a Jobs tab (the existing job tree) and a Repositories section listing each repository resource with its ref (branch or tag) and commit.
- R74. Recent, All, Runs and the pipeline page refresh through the existing 15-second polling, the run page through its 5-second polling, and the log viewer keeps its SSE stream.
- R75. Under Own scope these views show only the user's own pipelines and runs by R18; the All tree shows a folder only when it holds a visible pipeline.

**Documentation**

- R76. docs/rbac.md is rewritten for the catalogue, scopes, built-in roles, no-escalation rule, last-admin guard and the migration table; its matrix test is updated to the new document.
- R77. docs/security.md changes: the "Rogue agent registers" row splits into Tokens (expire within 365 days) and Robots (never expire, with R36-R39 as mitigations and the accepted risk stated); the credentials table gains a Robot token row (lifetime "until revoked or rotated"); the checklist gains robot guidance (pools of their own, hold until enabled for production pools, rotate after any suspected exposure) and the R47 audit line; the "Agent name taken over" row notes the R37 robot rule.
- R78. docs/agents.md describes robots beside registration tokens: `expiresAt` stays required for tokens, robots have none, and the troubleshooting row covers a rotated or revoked robot.
- R79. docs/web-ui.md is updated for every changed screen, the new screens (Tokens, Robots, Roles, Projects, Guide, pipeline tabs, environment tabs), the removal of the Approvals inbox (section 7, and the approve flow in docs/environments-and-approvals.md section 7), the new design plan in section 19, and section 17 (rerun stays not in v1; pipeline folders move out of "Not in v1"); docs/api/rest.md documents every new or changed route; an ADR records the M14b decisions.
- R80. docs/tech-debt.md resolves TD-77 (commit message), the stage-strip half of TD-76, the run filter of TD-81 and the last-deployment and deployments-tab parts of TD-82, and every new shortcut gets a row from TD-92 onward with its `shortcut:` comment.

**Approvals on the run page and environment pages**

- R81. The Approvals sidebar item and the `/approvals` inbox screen are removed; an old `/approvals` link opens the Dashboard.
- R82. When a run has pending approvals that the user can see (R18), the run page shows a banner at the top: "n approval(s) need(s) your review before this run can continue to <environment>" for the user's actionable approvals, or "Waiting for n approval(s) before <environment>" when the user can act on none; the Review button shows only when at least one approval has `canApprove: true`.
- R83. Review opens a side panel titled "Waiting for review" that groups the run's pending approvals by environment (a manual approval by its job); each shows "Approval", the environment as a link to its page, "Waiting for approval", the progress "n of m", an optional comment box, and Reject and Approve buttons; a refused decision keeps the panel open with the server's message, and the run polls again at once.
- R84. The panel also lists this run's decided approvals (approved, rejected, expired, canceled) with decider, time and comment, read through a run filter on the approvals list.
- R85. The Dashboard's approvals panel lists every pending approval the user can decide across the projects they can read, oldest first, each linking to its run page; the Dashboard sidebar item carries their count, with the accessible name "n approvals waiting for your review".
- R86. The waiting stage card shows a "Waiting" badge and "n check(s) in progress", where n counts the stage's pending approvals and lock waits.
- R87. The Environments list shows one row per environment: name and status, the status being the latest deployment's result icon with "<build number> on <pipeline>", or "Never deployed"; a row opens the environment page.
- R88. The environment page has a back arrow, the environment name and the tabs Deployments, Approvals and checks, and Resources.
- R89. Deployments lists every deployment job that targeted the environment, newest first, 50 at a time with Load more: result, run (build number and commit message, linking to the run), pipeline, stage and job, requester, when and duration; under Own scope it lists only own runs (R18).
- R90. Resources keeps today's table, tag edit and remove; "Add resource" is not added.
- R91. Approvals and checks shows a "Check execution order" table with columns Order, Display name, Type, Timeout and Details. Display name is the check kind in words (Approval, Branch control, Required template, Exclusive lock); Type is "Approval" for an approval and "Check" for the others; Timeout is shown for an approval and is a dash otherwise. Details shows approver initials for each listed user and role, at most four then "+N", for an approval; allowed branches for branch control; repository and paths for required template; nothing for an exclusive lock.
- R92. "Add new" opens the existing checks editor for a kind the environment does not have yet (one check per kind stays the rule), each row has Edit and Delete, and each save posts the whole ordered list through the existing checks API; the actions need `environments.checks.edit` in the environment's project (Own scope: environments the user created), and users without it see the table read-only.

### Key Flows

- F1. Define a restricted role and assign it
  - **Trigger:** A1 wants contractors to see only their own pipelines in project `web`.
  - **Actors:** A1, A3
  - **Steps:** A1 opens Roles, clones Own, renames it "Contractor", removes `runs.stage.start`, and saves; A1 opens Users, picks the contractor, assigns Contractor in project `web`; the contractor's next request uses it.
  - **Outcome:** The contractor sees Dashboard and Pipelines in `web` with only their pipelines and runs, plus Guide and My account.
  - **Covered by:** R14, R18, R23, R24, R25, R27, R31
- F2. Register an autoscaled fleet with a robot
  - **Trigger:** A1 sets up an autoscaling group for pool `linux-scale`.
  - **Actors:** A1, A5
  - **Steps:** A1 opens Robots, creates one, picks `linux-scale` from the pool list, reads the warning, copies the value once into the autoscaler's secret store; each new VM runs `ci-agent configure --token`; the robot's uses and last-used time grow and its agents list fills.
  - **Outcome:** Scale-out never stops for expiry; a leaked value is cut off by Rotate or Revoke.
  - **Covered by:** R33, R34, R36, R37, R38, R39
- F3. Prove the audit log is intact
  - **Trigger:** An external audit, or a database restore.
  - **Actors:** A6, A7
  - **Steps:** A6 has sealed every row; A7 takes the latest hourly head line from the log store, runs `ci-server audit verify` with it as anchor, or presses Verify on the Audit log screen.
  - **Outcome:** "Verified" with count and head, or the first broken row.
  - **Covered by:** R40-R48
- F4. Look up a task
  - **Trigger:** A2 writes a pipeline step and needs `FileCopy@1` inputs.
  - **Actors:** A2
  - **Steps:** A2 opens Guide, searches "copy", opens FileCopy@1 (Available), reads its inputs table and examples, follows a link to variables.md inside the Guide.
  - **Outcome:** The answer without leaving the product.
  - **Covered by:** R49-R52
- F5. Find which branch broke a stage
  - **Trigger:** A2 sees a red status on the Recent tab.
  - **Actors:** A2
  - **Steps:** A2 opens the pipeline, reads the Stages tab to see Deploy_production last failed on run 20261023.2 from `feature/login`, opens Branches to compare with `main`, opens the run, expands the failed stage card to see which job failed.
  - **Outcome:** A2 reaches the failing job in four clicks.
  - **Covered by:** R60, R67, R68, R69, R71
- F6. Approve a production release on the run
  - **Trigger:** A run of `inbox` reaches its Deploy_production stage, whose environment `production` has an approval check naming `release_manager`.
  - **Actors:** A2 (as requester), an approver holding Release Manager
  - **Steps:** The approver sees "1 approval waiting for your review" on the Dashboard item, opens the panel's link to the run, reads the banner "1 approval needs your review before this run can continue to production", presses Review, types a comment, presses Approve; the banner clears and the stage starts on the next poll.
  - **Outcome:** The release is approved without leaving the run, and the decision shows in the panel's decided list and in the audit log.
  - **Covered by:** R82, R83, R84, R85, R86

### Acceptance Examples

- AE1. **Covers R18, R20.** Given dev.tan holds Own in `web` and rm.lee queued run 41 of pipeline `inbox`, which rm.lee created, when dev.tan opens `/runs/41`, then the answer is "not found", and the Runs tab never lists run 41.
- AE2. **Covers R18.** Given dev.tan created pipeline `api` and a push triggered its run 52 with no requester, when dev.tan opens the Runs tab, then run 52 is listed, because the run belongs to a pipeline dev.tan owns.
- AE3. **Covers R20.** Given ops.wong holds a custom role with `runs.view` at All and `runs.cancel` at Own, when ops.wong cancels a run someone else requested on a pipeline ops.wong does not own, then the answer is `403`, not `404`.
- AE4. **Covers R27.** Given lee holds `users.edit` and `roles.view` but not `approvals.decide`, when lee assigns a role that grants `approvals.decide`, then the API refuses and names the missing permission.
- AE5. **Covers R28.** Given admin is the only enabled user with a global Admin assignment, when admin sets their own global role to Viewer, then the API refuses with a message naming the last-admin rule, and nothing changes.
- AE6. **Covers R26, R30.** Given the `production` environment's approval check lists `release_manager` in `approverRoles`, when an admin deletes the Release Manager role, then the API refuses and names the `production` check; after the check is changed, the delete succeeds.
- AE7. **Covers R32.** Given rm.lee held Release Manager in `platform` before the upgrade, when rm.lee approves a production release in `platform` after the upgrade, then the approval succeeds exactly as before.
- AE8. **Covers R35, R36.** Given the Tokens form, when an admin enters 400 days, then the form and the API refuse it; given the Robots form, no expiry field exists and the created robot shows "Never expires".
- AE9. **Covers R36.** Given robot `linux-scale` was rotated at 10:00, when a VM configures at 10:01 with the old value, then registration fails with `401`, and agents registered before 10:00 keep running jobs.
- AE10. **Covers R37.** Given agent `vm-7` in pool `linux-scale` was registered by token `fleet-2026-10`, when a VM configures as `vm-7` with robot `linux-scale`, then registration is refused; when the same robot re-registers `vm-9`, which it registered, it succeeds.
- AE11. **Covers R40, R45.** Given 10,000 sealed rows, when someone edits the `data` of row 5,000 directly in the database with the trigger disabled, then verify reports a hash mismatch at that row's sequence and stops there.
- AE12. **Covers R45, R46.** Given a superuser recomputes the whole chain after deleting row 5,000, when verify runs without an anchor, then it passes; when it runs with the 09:00 head line as anchor, then it fails because that sequence and hash are no longer in the chain.
- AE13. **Covers R42, R43.** Given an upgrade from M14 with 2,000 audit rows, when the server starts, then within one sealer pass every row has a sequence 1-2,000 in id order and verify passes.
- AE14. **Covers R51, R53.** Given `DotNetCli@1` (T2, no manifest), when a user opens it in the Guide, then it shows "Not in v1: after the v1 core"; `FileCopy@1` shows "Available"; the admin Tasks screen lists FileCopy@1 with a link to its Guide page and does not list DotNetCli@1.
- AE15. **Covers R52, R55.** Given a task page that links to `../migration/task-map.md`, when it renders in the Guide, then the link text shows as plain text and no migration page is reachable.
- AE16. **Covers R61, R63.** Given pipelines `web/frontend/site`, `web/api` and `tools` with no runs on `tools`, when a user opens All, then the tree shows folder `web` with subfolder `frontend` holding `site`, `api` under `web`, and `tools` at the root with "No runs yet".
- AE17. **Covers R66.** Given run 20261023.2 was created before the upgrade with display name "20261023.2 Fix the build", when the Runs tab lists it, then it reads "20261023.2 • Fix the build"; a run whose pipeline set `appendCommitMessageToRunName: false` shows the build number alone.
- AE18. **Covers R68.** Given stage `Smoke` last ran 80 runs ago, when a user opens the Stages tab, then `Smoke` shows "Not run in the last 50 runs".
- AE19. **Covers R71, R72.** Given a run whose `Deploy` stage failed, when a user expands its card, then it lists each job with result and duration, shows "Failed", and offers no rerun button; Run new in the header is available to a user with `runs.queue`.
- AE20. **Covers R11.** Given a user whose only assignment is Own in `web`, when they sign in, then the sidebar shows Dashboard, Pipelines, Guide and My account, and no Approvals item and no Agents, Project settings or Administration group.
- AE21. **Covers R82, R83.** Given run 20261023.2 waits on the `production` approval, rm.lee is listed in its check and dev.tan requested the run, when rm.lee opens the run, then the banner says "1 approval needs your review before this run can continue to production" with Review; when dev.tan opens it, then the banner says "Waiting for 1 approval before production" with no Review button.
- AE22. **Covers R83.** Given two approvers open the panel and the first approves a `minApprovals: 1` approval, when the second presses Reject, then the panel stays open with the server's "no longer pending" message and the run reloads.
- AE23. **Covers R81, R85.** Given a bookmark to `/approvals`, when a user opens it, then the Dashboard opens; given rm.lee can decide two approvals in two projects, the Dashboard item shows 2 and the panel lists both with links to their runs.
- AE24. **Covers R87, R89.** Given `staging` last received build 20261023.1 of `inbox` and `qa` was never deployed, when a user opens Environments, then `staging` reads "Succeeded, 20261023.1 on inbox" and `qa` reads "Never deployed"; the `staging` Deployments tab lists that deployment first.
- AE25. **Covers R91, R92.** Given `production` has an approval check with approver users lee, tan, wong, ng and ali and a branch control check, when a Viewer opens Approvals and checks, then the table lists both in order, the approval row shows four initials and "+1" with its timeout, there is no Add new, Edit or Delete; an admin sees Add new offering only Required template and Exclusive lock.


### Success Criteria

- The new design plan's review against the generic-default tells is written down, and the 1280px and 360px screenshots in both themes show no screen with a row of three or more bordered buttons and no free-text field where an existing object is chosen.
- `make test` passes with: the route-to-permission table test covering every user route, the migration test proving each old role's effective access is unchanged, the Own-scope tests per area of R18, the audit chain tests of AE11-AE13, and the Guide page-count test of R56.
- `ci-server audit verify` on a database upgraded from M14 reports "verified" with every pre-upgrade row sealed.
- The browser flows in `web/e2e/flows/` that used the inbox (`approvals.spec.js`, `retry.spec.js`, `smoke.spec.js`) are rewritten to approve from the run page and pass; no flow, screen or route is left that only the removed inbox used.

### Scope Boundaries

- In-run rerun of failed jobs, all jobs or one stage: cut, reason in Key Decisions; stays in docs/web-ui.md section 17 and goes to the roadmap as a scheduler item.
- Pipeline edit beyond the folder path: stays TD-79.
- Stage-card "checks passed" for check kinds other than approvals: the scheduler stores no outcome for branch control or required template checks, so the card shows approvals only.
- Signing the audit chain with a key held outside the database, and pushing head anchors to an external store: deferred; v1 logs the head hourly (R46).
- A robot rotation overlap window: deferred (Key Decisions).
- Custom scopes beyond All and Own (for example "my team"): deferred.
- Operator documents (security, runbooks, rbac, architecture) in the Guide: deferred; the Guide covers pipeline authoring.
- A theme switch in the UI: deferred; the theme follows the system.
- Deleting users: not added; disable stays the way to remove access.
- Analytics beyond pass rate and average duration over the latest 50 runs: deferred.
- A cross-project history of decided approvals: removed with the inbox; a run's decisions show on its page (R84) and every decision stays in the audit log.
- "Add resource" on the environment page, and a display name field on checks: not added; resources still join by agent registration, and a check's display name is its kind.

<!-- ce-section: work-relationships -->
### How This Work Fits Together

M14b covers seven areas in one milestone. This breakdown is the current understanding, not a committed roadmap.

- The redesign (R1-R13) is the surface the other five areas' screens use.
  - Roles and permissions (R14-R32) depend on the redesign for the Roles, Users and Projects screens, and every other area's screens depend on R11 and R16 for what they show.
  - Tokens and robots (R33-R39) depend on the redesign's multi-select (R7) and on the catalogue's Robots and Tokens permissions.
  - The audit chain (R40-R48) can proceed independently of the other areas; its UI indicator depends on the redesigned Audit log screen.
  - The Guide (R49-R58) can proceed independently; it shares the Tasks screen with the redesign.
  - Run history (R59-R75) depends on the redesign and on Own scope (R18) for what each user sees.
  - Approvals on the run page and environment pages (R81-R92) depend on the run page of run history (R71) and on the catalogue's approval and environment permissions; they share the stage card with R71 and R86.
- Later candidates, still to decide: in-run reruns (needs scheduler attempts), audit chain signing, pipeline edit (TD-79).

### Dependencies / Assumptions

- No new Go module: SHA-256, JSON canonicalization and the Guide's Markdown subset parser use the standard library (docs/architecture.md section 4).
- No new npm runtime package; the npm licence lint stays green.
- The existing leader lock (`internal/server/leader/leader.go:82`) hosts the sealer.
- The commit's first line is available at run creation for manual and triggered runs (`internal/server/runs/create.go:153`).
- Artifacts reach their stage through dispatch, job instance and stage records; if the run API does not yet expose the stage of each artifact, planning adds it for R71.
- New shortcuts take tech-debt ids from TD-92 onward (TD-91 is the highest today).
- Audit volume: about 5,000 rows a day, under 2 million a year. A sealer pass takes milliseconds; a full verify takes about 20 s at 2 million rows and is recorded as TD-93.

### Outstanding Questions

Every question deferred to planning is resolved:

- Robots share `registration_tokens` with a `kind` column; creators are `created_by_user_id` columns; the folder is `pipelines.folder`; R25 uses a version read with the user row (KTD1).
- The Guide block tree and `docs/embed.go` follow ADR 0022, Guide (KTD1).
- The API shapes follow ADR 0022 and docs/api/rest.md as U15 writes it; the runs list carries the stage strip (KTD1).
- `runs.authorize` stays out of the Own role, as R21 lists it (KTD1).

The document review left four product questions open. None blocks implementation: each has the default below, which `ce-work` follows unless the user decides otherwise.

- Open: auto-create against the pool picker. R34 keeps auto-create on Tokens, but a picker of existing pools and the pool-existence check leave it nothing to create. Default: a token with auto-create is exempt from the pool check, and its picker also accepts a new pool name while auto-create is ticked (U4, U11).
- Open: the Own role's `pipelines.create`. U7's connection check (R20) means an Own user can create a pipeline only on a connection they can see, and Own holds no `connections.view`. Default: keep R21 as written; an admin who wants Own users to create pipelines clones Own and adds `connections.view`.
- Open: `dashboard.view` at Own. It guards no route, so its scope changes nothing, and the Dashboard panels follow the scopes of `pipelines.view`, `runs.view` and `approvals.view`. Default: keep R16 and R18 as written; the built-in Own role holds those at Own, so its Dashboard shows only its own items.
- Resolved (coordinator, 2026-10-23): approver status through assignment. A user administrator could assign themselves a role named in an approval check's `approverRoles`. R27 now refuses any self-assignment change by a user who does not hold Admin (`403`, audited as refused); assigning that role to others still follows the R27 grant-coverage rule. U3 owns the check and its test.

### Sources / Research

- User request, verbatim: "in browser UI looks based old form filling i need morden design site and while register token allowed pool need dropdown i don't want to type manually and need multi selection option and Expires in days no limit/no expire option also give becasue i use that token autoscaling behind server basically robot token so split in to Token and Robots options user and role completely refactor - need able to create role and users not hardocde completely user configurable and cover all menus,submenu,project,action don't miss anything(Admin,users,viewer,own) here own is if i assigned own user can view their related items only not everything and audit log tamper protection need hash the with brefore log hash some thing like that". Additions relayed by the coordinator: the Guide ("don't give these information under taks give the seperate new sidebar menu called guide ... add all taks") and the pipeline run-history views from the user's screenshots.
- docs/rbac.md (roles, matrix, override rule, enforcement, audit events); docs/security.md lines 37, 38, 200, 301, 322; docs/agents.md "Registration tokens"; docs/web-ui.md sections 1, 5, 6, 10, 13, 14, 15, 17, 19; docs/adr/0021-web-ui-spa-embed-and-live-logs.md; docs/tasks/README.md tier table; docs/tech-debt.md TD-76, TD-77, TD-79, TD-84, TD-91.
- Code: `internal/server/api/server.go` route table (every user route and its permission); `internal/server/rbac/{permissions,principal,route}.go`; `internal/server/api/regtokens.go`; `internal/server/store/agents.go` Register; `internal/server/store/audit.go`; `internal/server/store/approvals.go:177`; `internal/server/api/approvals.go` eligibility; `internal/server/checks/checks.go:80-85`; `internal/server/runs/create.go`; `internal/lint/brand_test.go:39-42`; `scripts/web.sh:25-28`; `web/embed.go:21`; `web/src/app.jsx`, `web/src/lib/roles.js`, `web/src/screens/*`.
- Design guidance: the frontend-design skill (plan, review against the brief, build, critique) and taste-skill `references/app-screens.md` sections 3, 7, 8, 11, 13 and 14.

---

## Planning Contract

Product Contract preservation: unchanged. Outstanding Questions and the audit-volume assumption are resolved in place; no R, A, F or AE changed.

### Key Technical Decisions

- KTD1. **ADR 0022 owns the mechanisms.** The catalogue, grants and scopes, the `access` helper, `store.Visibility`, the `rbac_state` version, robots as a `kind` of registration token, the sealer, the trigger, the canonical bytes, the Guide embed and block tree, and the history, approvals and environment reads are built as docs/adr/0022-roles-own-scope-robots-audit-chain-and-guide.md states them. Units cite its sections and add only file-level deltas. Its refinements over the Product Contract stand: `GET /api/roles` stays signed-in with grants only for `roles.view`, no-escalation also covers removing or replacing an assignment, robot create and rotate are session-only, disable and enable get their own routes, `source_message` stores the subject the run name carries, three screen permissions guard no route, token and robot create check that pools and environments exist, and `runs.authorize` stays out of Own.
- KTD2. **One migration, landed first.** `migrations/0011_access.sql` holds every schema change, seed and backfill of M14b, so no later unit adds a migration and the schema is stable before any parallel work starts.
- KTD3. **Parallel units meet at named seams, not shared edits.** Each later area declares its new routes in its own `<area>Routes()` function, which `table()` in `internal/server/api/server.go` appends, and its matrix rows in its own `<area>MatrixRows()` function, which `matrixRows()` appends. U2 adds the calls and empty functions in the files the area unit then owns. The single route table and the "every route has a matrix row" test keep their meaning; only the source of the rows is split.
- KTD4. **Ownership predicates live in one store file.** `internal/server/store/owner.go` holds, per column-based area of R18, the Go function over a loaded row and the SQL fragment for lists, tested together in `owner_test.go` over the same fixtures (ADR 0022, Grants). Approval ownership stays in Go in `internal/server/api/approvals.go`, because it reads per-project roles and the approval snapshot (TD-92). U2 swaps every `inProject` call for `access` with ownership false; each area unit then wires the real owner. The interim never ships, and matrix rows stay valid through it because no matrix caller owns a fixture.
- KTD5. **The matrix gains two callers.** `m.user` (User role) and `m.own` (Own role) join the six callers in `internal/server/api/matrix_test.go`, so every row, including area rows, carries eight letters.
- KTD6. **SPA paths stay; new screens get new paths.** Existing paths keep working, including `/admin/regtokens` for Tokens. New paths: `/admin/robots`, `/admin/roles`, `/admin/projects`, `/guide` and `/guide/:page`. `/approvals` redirects to the Dashboard of the last project the user opened (R81). The sidebar groups of R10 do not depend on paths.
- KTD7. **Screen styles live beside their screens.** `web/src/style.css` holds the tokens (light and dark, R4) and the shared parts only. Each screen unit owns one CSS file under `web/src/screens/` that its screens import. esbuild bundles every import into the one hashed stylesheet, so the CSP stays unchanged.
- KTD8. **U9 builds every shared UI part.** `web/src/ui/` gains the icon set, page header, toolbar with search, overflow menu, status chip, side sheet, toast, searchable single and multi-select, and empty state (R5-R7). Screen units import these and do not edit `web/src/ui/`, except that U13 owns `DeployedGrid.jsx`, `RunRef.jsx` and the removal of `ApprovalDialog.jsx`.
- KTD9. **Screen titles are fixed.** The `h1` of each R10 screen is: Dashboard, Pipelines, Environments, Pools and agents, Tokens, Robots, Connections, Library, Users, Roles, Projects, Audit log, Tasks, Guide, My account. The smoke flow opens each by that name, so U9 renames the two old headings ("Registration tokens", "Users and roles") and the screen units keep the names.
- KTD10. **Screenshots cover both themes.** `shot()` in `web/e2e/setup.mjs` saves each screen at 1280px and 360px in light and dark, using Playwright's colour-scheme emulation, to `bin/web-e2e/shots/<name>-<width>-<theme>.png` (R9).
- KTD11. **Only U9 edits the browser-flow seed.** `internal/server/cli/web_e2e_test.go` gains an Own user `dev.tan` in project `web` and a User-role user. Later flows create what else they need through the UI or the API inside the flow. The harness runs as the one container `pipelines-webe2e`, so browser-flow runs never overlap.
- KTD12. **Pickers load whole lists.** The searchable selects of R7 read every page of their source list with `everyPage` and filter in the browser. `shortcut: pickers load every page of their list and filter in the browser, add a server-side name filter when a list passes about 500 items (TD-96)`.
- KTD13. **Each document has one owning unit.** docs/rbac.md belongs to U2, docs/agents.md and the registration-token runbook to U4, docs/web-ui.md section 19 to U9, and every other changed document to U15.
- KTD14. **Shortcut ids.** TD-92 to TD-95 are ADR 0022's. TD-96 is the picker shortcut of KTD12. A further shortcut takes the next free id. Each one has a `shortcut: <limit>, <when to upgrade> (TD-nn)` comment in code and a docs/tech-debt.md row.
- KTD15. **The Guide index loads once, on first use.** `internal/server/guide` parses the embedded pages once behind a `sync.Once` when a Guide route first asks, so no server wiring changes. A parse failure answers `500` on Guide routes only, and the R56 test fails the build first.

### High-Level Technical Design

The design plan, the server mechanisms and the routes are in docs/adr/0022-roles-own-scope-robots-audit-chain-and-guide.md. Three shapes matter for the units.

Unit waves (an arrow means "must land first"):

```mermaid
flowchart TB
  U1[U1 migration 0011] --> U2[U2 RBAC core]
  U2 --> U3[U3 roles and users API]
  U2 --> U4[U4 robots]
  U2 --> U5[U5 audit chain]
  U2 --> U6[U6 Guide backend]
  U2 --> U7[U7 run history backend]
  U2 --> U8[U8 approvals, environments, settings backend]
  U2 --> U9[U9 SPA shell and design system]
  U3 --> U10[U10 admin screens]
  U5 --> U10
  U9 --> U10
  U4 --> U11[U11 agents screens]
  U9 --> U11
  U6 --> U12[U12 Guide and Tasks screens]
  U9 --> U12
  U7 --> U13[U13 delivery screens]
  U8 --> U13
  U9 --> U13
  U8 --> U14[U14 environments and settings screens]
  U9 --> U14
  U10 --> U15[U15 docs, tech debt, full gates]
  U11 --> U15
  U12 --> U15
  U13 --> U15
  U14 --> U15
```

How a handler judges one object (`access`, ADR 0022 Grants):

```mermaid
flowchart TB
  A[load object, then access with perm, project, owned] --> B{scope of the area's view permission}
  B -->|None| N[404 not found]
  B -->|Own and not owned| N
  B -->|Own and owned, or All| C{scope of perm}
  C -->|None| F[403 missing permission]
  C -->|Own and not owned| O[403 own_scope]
  C -->|Own and owned, or All| P[handler runs]
```

One sealer pass on the leader (ADR 0022, Audit hash chain):

```mermaid
sequenceDiagram
  participant S as Sealer (leader term)
  participant DB as PostgreSQL
  S->>DB: BEGIN, advisory lock key 4
  S->>DB: read head (seq, hash)
  S->>DB: up to 1,000 unsealed rows by id, FOR UPDATE
  S->>S: seq, prev_hash, hash per row (one Canonical function)
  S->>DB: one UPDATE of the chain fields (trigger allows only this write)
  S->>DB: COMMIT, repeat until none left, then wait 1 s
```

### Sequencing

| Wave | Units | Runs in parallel | Starts when |
|---|---|---|---|
| 1 | U1 | no | at once |
| 2 | U2 | no | U1 lands |
| 3 | U3, U4, U5, U6, U7, U8, U9 | yes, seven workers; no file is shared (KTD3, KTD4) | U2 lands |
| 4 | U10, U11, U12, U13, U14 | yes, each as soon as its dependencies land | per the graph above |
| 5 | U15 | no | every other unit lands |

Each wave-3 and wave-4 unit works in its own git worktree, because six wave-3 units edit package `internal/server/api` and a half-made edit in a shared tree stops the others compiling. A unit merges as it lands, and the merged tree then passes `make test` and `make lint` (wave 3) or `scripts/web.sh build` (wave 4) before a unit that depends on it starts. Go tests from parallel workers can run at once: each test makes its own database from the template. Browser flows cannot (KTD11). Until a screen's unit lands, an M14 screen may break against a wave-3 API change, so the full smoke flow is a U15 gate. U9 gates on the smoke flow against the U2 tree.

### Assumptions

- The screen titles of KTD9 and the paths of KTD6 are the names the user sees; R10 fixes the menus, not the words of each heading.
- A role id proposed from a role name ("Contractor" to `contractor`) meets ADR 0022's id pattern after lower-casing and replacing other characters with `_`.
- Seeding one Own user and one User-role user is enough for the browser flows; robots, roles and folders are made inside the flows that test them.
- The 15-second sidebar poll of `GET /api/approvals?decidable=true` carries the same load as the inbox badge it replaces.

### Considered and not built

- Indexes on the `created_by_user_id` columns: lists are already bounded by project and page; ADR 0022 names the trigger to add them.
- A split of the route table into per-area tables beyond the KTD3 seams: the seams already let units run in parallel.
- Server push for the approvals badge: polling matches the existing pattern (ADR 0021).

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Migration 0011: schema, seeds and backfills | `migrations/0011_access.sql`, `internal/server/store/migrate_test.go` | none |
| U2 | RBAC core: catalogue, scopes, cache, `access`, route re-key | `internal/server/rbac/`, `internal/server/store/owner.go`, `internal/server/api/server.go`, `internal/server/api/access.go`, `internal/server/api/matrix_test.go`, `docs/rbac.md` | U1 |
| U3 | Roles and users API with guards | `internal/server/api/roles.go`, `internal/server/api/users.go`, `internal/server/store/roles.go` | U2 |
| U4 | Robot tokens and registration binding | `internal/server/api/robots.go`, `internal/server/api/regtokens.go`, `internal/server/store/agents.go`, `docs/agents.md` | U2 |
| U5 | Audit hash chain: sealer, verify, CLI, API | `internal/server/auditchain/`, `internal/server/api/audit.go`, `internal/server/cli/` | U2 |
| U6 | Guide backend | `docs/embed.go`, `internal/server/guide/`, `internal/server/api/guide.go`, `internal/server/api/tasks.go` | U2 |
| U7 | Run history backend and Own for pipelines and runs | `internal/server/api/pipelines.go`, `internal/server/api/runs.go`, `internal/server/store/runs.go`, `internal/server/runs/create.go` | U2 |
| U8 | Approvals, environments and project settings backend | `internal/server/api/approvals.go`, `internal/server/api/environments.go`, `internal/server/store/environments.go` | U2 |
| U9 | SPA shell and design system | `docs/web-ui.md` section 19, `web/src/style.css`, `web/src/app.jsx`, `web/src/ui/`, `web/e2e/` | U2 |
| U10 | Admin screens | `web/src/screens/Users.jsx`, `Roles.jsx`, `Projects.jsx`, `Audit.jsx`, `Account.jsx` | U3, U5, U9 |
| U11 | Agents screens | `web/src/screens/Agents.jsx`, `Tokens.jsx`, `Robots.jsx` | U4, U9 |
| U12 | Guide and Tasks screens | `web/src/screens/Guide.jsx`, `Tasks.jsx` | U6, U9 |
| U13 | Delivery screens with approvals on the run page | `web/src/screens/Dashboard.jsx`, `Pipelines.jsx`, `Pipeline.jsx`, `Run.jsx`, `run/` | U7, U8, U9 |
| U14 | Environments, Connections and Library screens | `web/src/screens/Environments.jsx`, `Environment.jsx`, `ChecksEditor.jsx`, `Connections.jsx`, `Library.jsx` | U8, U9 |
| U15 | Documentation, tech debt and full verification | `docs/security.md`, `docs/api/rest.md`, `docs/web-ui.md`, `docs/tech-debt.md` | U1-U14 |

### U1. Migration 0011: schema, seeds and backfills

- **Goal:** Every M14b table, column, constraint, trigger, seed and backfill exists in one forward-only migration.
- **Requirements:** R19, R21, R32, R35, R36, R40, R44, R63, R66; AE7, AE13, AE17.
- **Dependencies:** none.
- **Files:** `migrations/0011_access.sql` (new); `internal/server/store/migrate_test.go`; `internal/server/store/audit_test.go` (`TestListAuditFilters` backdates rows with an UPDATE the new trigger refuses; it inserts them with an explicit `at` instead).
- **Approach:** The SQL follows ADR 0022 sections Migration, Robot tokens, Audit hash chain and Run history. In order:
  1. Roles: `description` and `created_at` on `roles`; `role_grants`; `rbac_state` at version 1; the R32 mapping as a `VALUES (old, new)` list joined to `role_permissions`, skipping `admin`; the `user` and `own` roles with R21's grants written as explicit catalogue ids; then drop `role_permissions` and `permissions`.
  2. Tokens and agents: `kind`, `last_used_at` and `rotated_at` on `registration_tokens`, a nullable `expires_at`, the two checks of ADR 0022; `agents.registration_token_id`, backfilled from each agent's newest `agent.register` or `agent.reregister` audit row.
  3. Owners and history: `created_by_user_id` on `pipelines`, `environments`, `connections` and `variable_groups`, backfilled from the `*.create` audit rows by target id (R19); `pipelines.folder`; `runs.source_message`, backfilled from the run name when it starts with the build number and a space.
  4. Audit: `seq`, `prev_hash` and `hash` with their check and the unsealed partial index; the guard trigger for UPDATE and DELETE and the TRUNCATE trigger; `audit_chain_state`.
  5. The fixtures that `migrate_test.go` builds on schemas older than 0011 (`TestMigrateChecks`, `TestMigrateWeb` and the new cases) use raw SQL INSERTs naming only that version's columns, so U7 and U8, which change the pipeline, run, environment and connection INSERTs, cannot break them.
- **Patterns to follow:** `migrations/0010_web.sql` and its `TestMigrateWeb` case; `migrations/0001_init.sql` seed style.
- **Test scenarios:**
  - An 0010 database with a `pipeline.create` audit row for pipeline 7 by user 3 migrates to `pipelines.created_by_user_id = 3`; a pipeline with no such row keeps `NULL`.
  - An agent registered by token 5 and then re-registered by token 6 gets `registration_token_id = 6`.
  - Covers AE17. A run named "20261023.2 Fix the build" with build number "20261023.2" gets `source_message` "Fix the build"; a run whose name is its build number gets `''`.
  - `developer`'s grants after migration equal R32's rows for `pipelines.manage`, `runs.queue`, `runs.cancel` and `*.read`, all at `all`; `admin` has no `role_grants` rows; `user` and `own` carry R21's grants with Own scopes where R21 says Own.
  - A `robot` row with an `expires_at`, a `token` row without one, and a `robot` row with `auto_create` each fail their check.
  - An UPDATE of `data` on an unsealed audit row fails; an UPDATE setting only `seq`, `prev_hash` and `hash` on an unsealed row succeeds; any UPDATE of a sealed row, any DELETE and a TRUNCATE fail.
  - Migrating an already migrated database applies nothing.
- **Verification:** the store migration tests pass against `pipelines-testdb`.

### U2. RBAC core: catalogue, scopes, cache, access helper, route re-key

- **Goal:** Every user route is judged on one catalogue permission with an All or Own scope, role changes reach every replica on the next request, and the seams for the parallel units exist.
- **Requirements:** R12, R14-R17, R20, R24, R25, R32, R76; AE7.
- **Dependencies:** U1.
- **Files:**
  - `internal/server/rbac/catalogue.go` (new), `permissions.go`, `principal.go`, `route.go`, `cache.go` (new), `rbac_test.go`.
  - `internal/server/store/roles.go` (matrix read with grants and version), `internal/server/store/users.go` (`userCols` reads `rbac_state.version`), `internal/server/store/owner.go` (new), `internal/server/store/owner_test.go` (new).
  - `internal/server/api/server.go`, `internal/server/api/access.go` (new: `access`, `GET /api/permissions`), `internal/server/api/me.go` (`effective`), `internal/server/api/matrix_test.go`, `internal/server/api/access_migrate_test.go` (new).
  - Constant renames and `inProject` to `access` swaps in `internal/server/api/approvals.go`, `agents.go`, `audit.go`, `connections.go`, `environments.go`, `logs.go`, `pipelines.go`, `pools.go`, `projects.go`, `regtokens.go`, `runs.go`, `securefiles.go`, `tasks.go`, `timeline.go`, `users.go`, `variablegroups.go`.
  - Seam stubs (KTD3): `internal/server/api/roles.go`, `robots.go`, `guide.go` (new files) and `roles_test.go`, `robots_test.go`, `audit_test.go`, `guide_test.go`, `environments_test.go` (new test files), plus the empty seam functions in `audit.go`, `pipelines.go`, `environments.go` and `pipelines_test.go`.
  - `internal/server/cli/serve.go` (the cache replaces the one-time `LoadMatrix`); `docs/rbac.md`.
- **Approach:**
  1. Catalogue, `Scope`, `Visibility` and the cache as ADR 0022 sections Permission catalogue, Grants and Role changes state them. `checks.Validate` takes `Known` from the cache, so new roles are valid in `approverRoles`.
  2. `owner.go` holds the R18 pairs for pipelines, runs, environments, connections, variable groups, secure files, agents, tokens and robots, users and audit (KTD4).
  3. Re-key every row of `table()` to the ADR's mapping; add the seam calls and stubs; route gates read the principal from the cache.
  4. The matrix test adds `m.user` and `m.own` (KTD5) and asserts that each route's permission is a catalogue id or a marker, and that a Global-judged permission sits only on a Global route.
  5. `access_migrate_test.go` freezes the M14 route table (method, pattern, old permission, scope, plus the handler-level `releases.approve` check), builds a database at 0010, records each seeded role's answer globally and in a project, migrates, and compares with the new table and matrix.
  6. Rewrite docs/rbac.md for the catalogue, scopes, built-in roles, no-escalation (including U3's password-reset and disable cover), last-Admin guard and the R32 table; `TestMatrixMatchesDocs` parses the new tables. It also states Own's limit: Own narrows what a user sees and acts on through the API, not what their pipelines' runs use. A run receives every variable group, secure file and connection it names, and deploys to any environment whose checks pass.
- **Execution note:** Write the migration equivalence test before re-keying the table; it is the proof that no access changes on upgrade.
- **Patterns to follow:** `internal/server/rbac/principal.go` override rule; `inProject` in `internal/server/api/environments.go`; `TestMatrix` in `internal/server/api/matrix_test.go`; `TestMatrixMatchesDocs` in `internal/server/rbac/rbac_test.go`.
- **Test scenarios:**
  - A user with global Viewer and Own in `web` gets `Scope(runs.view, "web") = Own` and `Scope(runs.view, "platform") = All`.
  - A user who is Admin only in project `other` gets `None` for `users.view` asked in `other`, because Global-judged permissions read the global assignment.
  - A user whose only assignment is Own in `web` holds `guide.view` (Any-judged).
  - `admin` holds a catalogue id that has no `role_grants` row at All.
  - Covers AE1. `access` on a run the caller does not own, with `runs.view` at Own, answers `404`.
  - Covers AE3. `access` on a visible run with `runs.cancel` at Own, not owned, answers `403 own_scope`.
  - `Visibility.Where` with Own in `web` and All in `platform` returns `web` rows only when owned, every `platform` row, and other projects by the global scope.
  - Each `owner.go` pair gives the same answer in Go and in SQL over one shared fixture set.
  - After another connection bumps `rbac_state.version` and adds a grant, the next request on a second `Server` sharing the database sees the grant (R25).
  - A database error while reading the user and version answers `500`, never a pass.
  - Covers AE7. For every seeded role and every M14 route, globally and in a project, the answer after 0011 equals the answer at 0010.
  - `GET /api/me` returns `effective` with the global and each project scope map; `GET /api/permissions` returns the catalogue in menu order for any signed-in user and `401` without a session.
  - Every existing matrix row keeps its M14 letters for the six old callers.
- **Verification:** `make test` passes in `scripts/dev.sh`, including the matrix, migration equivalence, rbac and owner tests.

### U3. Roles and users API with guards

- **Goal:** Admins create, clone, edit and delete roles and manage users, and no API path escalates access or removes the last enabled global Admin.
- **Requirements:** R18 (Users row), R20, R22, R23, R26-R31; F1; AE4, AE5, AE6.
- **Dependencies:** U2.
- **Files:** `internal/server/api/roles.go`, `internal/server/api/roles_test.go`, `internal/server/api/users.go`, `internal/server/api/users_test.go`, `internal/server/store/roles.go`, `internal/server/store/roles_test.go` (new), `internal/server/store/users.go`.
- **Approach:**
  1. `roleRoutes()` declares the role routes and `POST /api/users/{id}/disable` and `/enable` (ADR 0022, Permission catalogue and Guards). Every role write bumps `rbac_state.version` and writes `role.create`, `role.update` (old and new grants) or `role.delete` in its transaction.
  2. `PATCH /api/users/{id}` keeps profile and assignments only; the escalation check covers added, replaced and removed assignments. Resetting another user's password and disabling or enabling another user also need the caller's grants to cover every grant the target holds, in every assignment. Otherwise `users.resetpassword` would be a path to Admin, which the no-escalation Key Decision rules out.
  3. The last-Admin guard takes `store.LockBootstrap`, applies the change, and rolls back with `409 last_admin` when `CountEnabledGlobalAdmins` is zero.
  4. Users at Own scope see and act on their own account only (R18).
- **Patterns to follow:** `bootstrap` in `internal/server/cli/bootstrap.go` for the lock and count; `rolesBody` handling in `internal/server/api/users.go`.
- **Test scenarios:**
  - Covers F1. Cloning `own` as "Contractor" without `runs.stage.start` and assigning it in `web` changes the contractor's next request.
  - Covers AE4. A caller with `users.edit` and `roles.view` but no `approvals.decide` assigning a role that grants it gets `403 escalation` naming `approvals.decide`.
  - A caller holding a permission at Own only cannot create a role granting it at All.
  - A user administrator without Admin cannot remove another user's global Admin assignment (`403 escalation`).
  - A caller holding `users.resetpassword` and `users.disable` without Admin gets `403 escalation` when resetting an Admin's password or disabling an Admin.
  - Covers AE5. Demoting the only enabled global Admin to Viewer answers `409 last_admin`, and the assignment is unchanged.
  - Two admins demoting each other at once leave exactly one enabled global Admin.
  - Disabling the last enabled global Admin answers `409 last_admin`; disable and enable otherwise succeed and are audited.
  - PATCH or DELETE of `admin` answers `409 locked`.
  - Covers AE6. Deleting `release_manager` while a check names it answers `409 in_use` naming the check and the holders; after the check changes, the delete succeeds.
  - A role id that breaks the id pattern answers `400`; the id cannot change after create.
  - `GET /api/roles` omits grants and holders for a caller without `roles.view`.
  - Covers R30. An approval check naming a role created a moment ago saves; one naming an unknown role answers `400`.
  - `role.update` audit data carries the old and new grants.
- **Verification:** the role and user API tests pass, and the role rows of the matrix test pass for all eight callers.

### U4. Robot tokens and registration binding

- **Goal:** Autoscaled agents register with never-expiring robot tokens that can be rotated and revoked, and a robot cannot take over an agent it did not register.
- **Requirements:** R18 (Agents, Tokens and robots rows), R33-R39, R78; F2; AE8, AE9, AE10.
- **Dependencies:** U2.
- **Files:** `internal/server/api/robots.go`, `internal/server/api/robots_test.go`, `internal/server/api/regtokens.go`, `internal/server/api/agentapi.go`, `internal/server/api/agentapi_test.go`, `internal/server/api/agents.go`, `internal/server/api/admin_agents_test.go`, `internal/server/store/regtokens.go`, `internal/server/store/agents.go`, `internal/server/store/agents_test.go`, `docs/agents.md`, `docs/runbooks/rotate-registration-token-and-agent-secret.md`.
- **Approach:**
  1. `robotRoutes()` declares the robot routes of ADR 0022, Robot tokens; create and rotate are session-only.
  2. `/api/regtokens` keeps kind `token` only and its 1-365-day expiry; both create routes check that every named pool and environment exists.
  3. `store.Register` accepts a null expiry, records `last_used_at` and `registration_token_id`, and applies the robot re-registration rule before the upsert.
  4. `GET /api/agents` takes `registeredBy`; agent, token and robot lists and actions apply Own through `owner.go`.
  5. docs/agents.md and the rotation runbook describe robots. The troubleshooting row also covers a robot refused for an agent name that another token or robot registered, for example a recycled hostname: delete that agent, or configure VMs with a unique `--name`. The server's warn log names the agent and pool.
- **Patterns to follow:** `register` in `internal/server/api/agentapi.go` and `Register` in `internal/server/store/agents.go`; `internal/server/api/regtokens.go` validation.
- **Test scenarios:**
  - Covers AE8. A token with an expiry 400 days out answers `400`; a created robot has no `expiresAt`.
  - Covers AE9. After a rotate, registering with the old value answers the unknown-token `401`; an agent registered before the rotate keeps getting jobs.
  - Covers AE10. Robot `linux-scale` re-registering `vm-7`, which token `fleet-2026-10` registered, gets the unknown-token `401` and a warn log with name, pool and client address; re-registering `vm-9`, which it registered, succeeds.
  - A kind `token` keeps today's re-registration rule.
  - A revoked robot answers `401`; a robot with `maxUses` 2 refuses the third registration.
  - Registration through a robot sets `last_used_at` and writes `robotId` and `robotName` in the audit data.
  - Robot create with an API token answers `403`; with auto-create answers `400`.
  - Token or robot create naming a missing pool or environment answers `400` naming it.
  - `/api/regtokens` never lists robots; `/api/robots` never lists tokens.
  - `GET /api/agents?registeredBy=<robot>` lists exactly the robot's agents.
  - A caller with `regtokens.view` at Own sees only tokens they created; with `agents.view` at Own, only agents their tokens or robots registered.
  - `robot.create`, `robot.rotate` and `robot.revoke` are audited with the robot's id and name.
- **Verification:** registration, robot and agent tests pass, and the robot rows of the matrix test pass.

### U5. Audit hash chain: sealer, verify, CLI and API

- **Goal:** Every audit row is sealed into a SHA-256 chain on the leader, and anyone with `audit.verify` can prove the chain intact, by CLI or API, against an anchor.
- **Requirements:** R18 (Audit log row), R40-R46, R48 (API side); F3; AE11, AE12, AE13.
- **Dependencies:** U2.
- **Files:** `internal/server/auditchain/chain.go`, `sealer.go`, `verify.go` (new) and `chain_test.go`, `sealer_test.go`, `verify_test.go` (new); `internal/server/store/store.go` (`LockAuditChain = 4`); `internal/server/store/audit.go`, `internal/server/store/audit_test.go`; `internal/server/api/audit.go`, `internal/server/api/audit_test.go`; `internal/server/cli/cli.go`, `internal/server/cli/serve.go`, `internal/server/cli/cli_test.go`.
- **Approach:**
  1. `Canonical`, the sealer pass and `Verify` follow ADR 0022, Audit hash chain; one function produces the canonical bytes for sealing and verifying.
  2. The sealer joins the leader term in `serve.go` beside the scheduler and logs the head every hour and at each term start.
  3. `ci-server audit verify [--anchor <seq>:<hex>]` exits 0 when verified, 1 when broken, 2 on error; `auditRoutes()` declares `POST /api/audit/verify` and `GET /api/audit/chain`; both store the result in `audit_chain_state`.
  4. `GET /api/audit` at Own lists only rows whose actor is the caller.
  5. `shortcut: verify walks the whole chain on every call, about 20 s at 2 million rows, verify from a checkpoint signed outside the database when a full walk passes 30 s (TD-93)`.
- **Patterns to follow:** `retention.New(...).Run` in the leader term of `internal/server/cli/serve.go`; `store.XactLock`; `bootstrap-admin` in `internal/server/cli/cli.go`.
- **Test scenarios:**
  - A golden test pins the canonical bytes of a row with nested data, a null actor and a decimal number: keys sorted, the number as stored, `at` in UTC with microseconds.
  - Covers AE11. With 10,000 sealed rows, editing row 5,000's `data` with the trigger disabled makes verify report a hash mismatch at that sequence.
  - Covers AE12. After a full recompute that drops row 5,000, verify without an anchor passes and with the earlier head as anchor fails with "anchor missing".
  - Covers AE13. A database at 0010 with 2,000 audit rows, migrated and given one sealer pass, has sequences 1 to 2,000 in id order, and verify passes.
  - Deleting a sealed row with the trigger disabled gives a sequence gap; changing a `prev_hash` gives a previous-hash mismatch.
  - Two sealers started at once leave a gap-free chain.
  - A row committed after a later id was sealed gets the next sequence.
  - An empty chain verifies with count 0; verify reports the count and the age of unsealed rows.
  - A second verify while one runs answers `409 busy`; `GET /api/audit/chain` before any verify reports not yet checked.
  - The CLI on a migrated database exits 0 and prints the head; on a broken chain it exits 1.
  - A caller with `audit.view` at Own lists only their own rows.
- **Verification:** auditchain, audit API and CLI tests pass.

### U6. Guide backend

- **Goal:** The server serves every task page and the four authoring references as block trees, with each task's availability.
- **Requirements:** R49-R52, R54-R58 (server side); F4; AE14, AE15.
- **Dependencies:** U2.
- **Files:** `docs/embed.go` (new); `internal/server/guide/guide.go`, `internal/server/guide/guide_test.go` (new); `internal/server/api/guide.go`, `internal/server/api/guide_test.go`; `internal/server/api/tasks.go`, `internal/server/api/tasks_test.go`.
- **Approach:**
  1. `docs/embed.go` embeds the R55 page set and `tasks/README.md`, as ADR 0022, Guide states.
  2. The parser handles the Markdown subset the pages use and resolves links per R52; the index loads once on first use (KTD15).
  3. `guideRoutes()` declares `GET /api/guide` and `GET /api/guide/{page}` under `guide.view`; `available` comes from the task catalogue in `s.opts.Tasks`.
  4. `GET /api/tasks` drops `inputs` (R53).
- **Patterns to follow:** `migrations/embed.go`; `internal/server/tasks/catalog.go` for availability.
- **Test scenarios:**
  - Covers R56. Every embedded page parses, and the task page count equals the `docs/tasks/*.md` files other than README.md.
  - No block in any page links outside the page set.
  - Covers AE15. A link to `../migration/task-map.md` becomes plain text inlines.
  - A link to `../variables.md#predefined` becomes a Guide link to page `variables` with that anchor.
  - Raw HTML such as `<b>x</b>` stays text.
  - A fenced block keeps its language and text; a nested list keeps its depth; a table keeps its column alignment.
  - Covers AE14. `GET /api/guide` marks `FileCopy@1` available and `DotNetCli@1` not available with tier T2 and the README's meaning.
  - `GET /api/guide/no-such-page` answers `404`.
  - A user whose only assignment is Own in `web` gets `200`; a user with no assignment gets `403`.
- **Verification:** guide and API tests pass, and the brand lint still passes.

### U7. Run history backend and Own for pipelines and runs

- **Goal:** The API serves folders, the stored commit subject, stage strips and the Stages, Branches and Analytics reads, and every pipeline and run read honours Own.
- **Requirements:** R18 (Pipelines, Runs, Dashboard and `runs.queue` rows), R20, R59-R73 (server side), R75; F5; AE1, AE2, AE16, AE17, AE18.
- **Dependencies:** U2.
- **Files:** `internal/server/api/pipelines.go`, `internal/server/api/pipelines_test.go`, `internal/server/store/pipelines.go`, `internal/server/store/pipelines_test.go`, `internal/server/api/runs.go`, `internal/server/api/runs_test.go`, `internal/server/store/runs.go`, `internal/server/store/runs_test.go`, `internal/server/runs/create.go`, `internal/server/api/timeline.go`, `internal/server/api/timeline_test.go`, `internal/server/store/timeline.go`, `internal/server/store/timeline_test.go`, `internal/server/store/artifacts.go`, `internal/server/store/artifacts_test.go`, `internal/server/api/logs.go`, `internal/server/api/logstream.go`, `internal/server/api/logs_test.go`, `internal/server/api/logstream_test.go`, `internal/server/api/deployments.go`, `internal/server/store/deployments.go`, `internal/server/api/deployments_test.go`.
- **Approach:**
  1. Pipeline create takes `folder` and sets the creator. It judges the named connection with `access` on `connections.view` and answers `404` for a connection outside the caller's scope (R20). `historyRoutes()` declares the move, stages, branches and analytics routes of ADR 0022, Run history.
  2. `runs/create.go` stores `source_message` after the `appendCommitMessageToRunName` clear.
  3. The runs list carries `sourceMessage`, `requestedBy` and the stage strip from one `run_stages` query per page; the timeline gains times and `dependsOn`; run artifacts gain their stage.
  4. Every pipeline, run, timeline, log, log-stream and current-deployments read applies the Own pairs from `owner.go`; Branches and Analytics count only visible runs.
- **Patterns to follow:** cursor paging in `internal/server/api/runs.go`; `runs_pipeline_branch_idx` for Branches; `failingPipelines` in `internal/server/api/pipelines.go`.
- **Test scenarios:**
  - Covers AE1. An Own user in `web` gets `404` for run 41 of a pipeline someone else created and requested, and the runs list omits it.
  - Covers AE2. Run 52 with no requester on a pipeline the Own user created is listed.
  - `runs.queue` at Own on a pipeline the caller does not own answers `403 own_scope`.
  - Creating a pipeline on a connection outside the caller's `connections.view` scope answers `404`.
  - Covers AE16. Pipelines created with folders `web/frontend`, `web` and `''` return those folders in the list.
  - A folder with nine segments, a segment breaking the project-name rule, or over 255 characters answers `400`.
  - Moving a pipeline writes `pipeline.update` with the old and new folder; a caller without `pipelines.move` gets `403`.
  - Covers AE17. A run of a pipeline with `appendCommitMessageToRunName: false` stores an empty `source_message`.
  - Covers AE18. A stage last run 80 runs ago is absent from the Stages answer's last-50 window and returned as not run.
  - Branches returns the newest run per branch, newest first.
  - Analytics counts Succeeded and SucceededWithIssues over the latest 50 completed runs and returns both counts.
  - The runs list returns each run's stages in position order.
  - The timeline returns `startedAt`, `finishedAt` and `dependsOn`; run artifacts carry their stage.
  - The log read and the log stream of a run outside the caller's scope answer `404`.
- **Verification:** pipeline, run, timeline, log and deployment tests pass, and the history rows of the matrix test pass.

### U8. Approvals, environments and project settings backend

- **Goal:** The run page and Dashboard can read a run's approvals and the caller's decidable approvals, environments carry their deployments, and approvals, environments, connections, variable groups and secure files honour Own.
- **Requirements:** R18 (Approvals, Environments, connections, variable groups and Secure files rows), R20, R84, R85, R87, R89, R92 (server side); F6; AE21, AE22, AE23, AE24.
- **Dependencies:** U2.
- **Files:** `internal/server/api/approvals.go`, `internal/server/api/approvals_test.go`, `internal/server/store/approvals.go`, `internal/server/store/approvals_test.go`, `internal/server/api/environments.go`, `internal/server/api/environments_test.go`, `internal/server/api/checks_test.go`, `internal/server/store/environments.go`, `internal/server/store/environments_test.go`, `internal/server/api/connections.go`, `internal/server/api/connections_test.go`, `internal/server/store/connections.go`, `internal/server/store/connections_test.go`, `internal/server/api/variablegroups.go`, `internal/server/api/variablegroups_test.go`, `internal/server/api/securefiles.go`, `internal/server/api/securefiles_test.go`, `internal/server/store/library.go`, `internal/server/store/library_test.go`.
- **Approach:**
  1. `GET /api/approvals` gains `runId` (every status, with decisions) and `decidable=true`, with ownership in Go after the SQL project filter. `shortcut: approvals Own filter and decidable=true run in Go after the SQL project filter, so a page can come back short, move it into SQL when pending approvals across visible projects pass about 500 (TD-92)`.
  2. `GET /api/environments` gains the `project` filter and `lastDeployment`; `environmentRoutes()` declares `GET /api/environments/{id}/deployments`. Both use the run Own pair from `owner.go`. `shortcut: lastDeployment and the deployments tab group run_jobs at read time, write a deployment row on job completion when the environments list p95 passes 100 ms (TD-95)`.
  3. Environment, connection and variable-group create set the creator; their lists, reads and actions, and those of secure files, apply Own.
- **Patterns to follow:** `eligibility` in `internal/server/api/approvals.go`; `run_jobs_environment_idx` and existing environment reads in `internal/server/store/environments.go`.
- **Test scenarios:**
  - Covers AE21. For a run waiting on `production`, `runId` returns the approval with `canApprove: true` for rm.lee, listed in the check, and `false` for dev.tan, the requester.
  - Covers AE22. The second of two approvers rejecting an approval already approved under `minApprovals: 1` gets `409 not_pending`.
  - Covers AE23. `decidable=true` returns rm.lee's two pending approvals in two projects, oldest first.
  - `runId` of a run outside the caller's scope answers `404`; decided approvals carry decider, time and comment.
  - Covers AE24. `staging`'s `lastDeployment` names build 20261023.1 of `inbox` with its result; `qa`'s is null; the `staging` deployments page lists that deployment first.
  - The deployments list pages 50 at a time with a cursor and reports the worst result over a job's instances.
  - An Own caller's deployments list holds only their own runs.
  - Environment, connection and variable-group create record the creator.
  - With `connections.view` at Own, another user's connection answers `404`; with view at All and edit at Own, its PATCH answers `403 own_scope`.
  - With `securefiles.view` at Own, a file someone else uploaded is absent from the list.
- **Verification:** approval, environment and library tests pass, and the environment rows of the matrix test pass.

### U9. SPA shell and design system

- **Goal:** The SPA has a written design plan, tokens for light and dark, the shared parts, and a permission-driven sidebar shell that every screen unit builds on.
- **Requirements:** R1-R12, R81 (redirect), R85 (sidebar count), R79 (section 19); AE20, AE23 (redirect).
- **Dependencies:** U2.
- **Files:**
  - `docs/web-ui.md` (section 19 only).
  - `web/src/style.css`, `web/src/app.jsx` (drops its imports of `lib/roles.js` and `screens/Approvals.jsx` and the `/approvals` screen), `web/src/hooks.js`, `web/src/lib/router.js`, `web/src/lib/router.test.js`, `web/src/lib/nav.js` (new), `web/src/lib/nav.test.js` (new). `Dashboard.jsx` still imports `lib/roles.js` and `screens/Approvals.jsx`, so U13 deletes them.
  - `web/src/ui/` (new parts per KTD8, restyled existing parts; not `DeployedGrid.jsx`, `RunRef.jsx` or `ApprovalDialog.jsx`).
  - `web/src/screens/Login.jsx`, `NotFound.jsx`; rename `RegTokens.jsx` to `Tokens.jsx`; heading-only edits to `Tokens.jsx` and `Users.jsx` (KTD9); stub `Roles.jsx`, `Projects.jsx`, `Robots.jsx`, `Guide.jsx` with their page headers.
  - `web/e2e/setup.mjs`, `web/e2e/flows/smoke.spec.js`, `web/e2e/flows/login.spec.js`, `internal/server/cli/web_e2e_test.go`.
- **Approach:**
  1. Write section 19 first, per R1: brief, idea, colour, type, layout, principles, then the review against the frontend-design tells and taste-skill app-screens section 14, recording what changed and why.
  2. Tokens on `:root` with the dark set under `prefers-color-scheme: dark`; system font stacks; status colours paired with shape and label.
  3. Shared parts, then the shell of R3. Menu items come from the catalogue's screens and the caller's effective grants (R11, R12); the Dashboard item carries the `decidable=true` count with the R85 accessible name.
  4. `smoke.spec.js` opens every KTD9 screen in both themes and sizes; the AE6 Users-screen assertions move to U10's `admin.spec.js`.
- **Execution note:** Section 19 is written and reviewed before any markup changes.
- **Patterns to follow:** `web/src/ui/Status.jsx` (colour never the only signal); `usePoll` in `web/src/hooks.js`; `shot` in `web/e2e/setup.mjs`.
- **Test scenarios:**
  - Covers AE20. `nav.js` gives a user whose only assignment is Own in `web` Dashboard, Pipelines, Guide and My account, and no Agents, Project settings or Administration group.
  - A Viewer sees the Agents group with Pools and agents only, without Tokens and Robots; a user with no assignment sees no Guide item and still sees My account.
  - `router.js` maps `/admin/robots`, `/admin/roles`, `/admin/projects`, `/guide` and `/guide/:page`; `/approvals` resolves to the Dashboard of the last project.
  - The smoke flow opens every KTD9 screen at 1280px and 360px in light and dark with its heading, no busy region and no alert.
  - At 360px the sidebar is behind the menu button and the page has no horizontal scroll.
  - Keyboard Tab from the menu button shows a visible focus ring on the first sidebar item.
  - Keyboard only: a side sheet takes focus on open, keeps it inside, closes on Esc and returns focus to its opener; the overflow menu moves with the arrow keys and closes on Esc; the multi-select is a combobox with a listbox, filters as the user types, adds with Enter and removes the last chip with Backspace.
  - Covers AE23. Opening `/approvals` lands on the Dashboard.
  - The newcomer password flow in `login.spec.js` still passes.
- **Verification:** `scripts/web.sh build` passes its self-checks; the smoke and login flows pass in `scripts/web.sh e2e`; screenshots land under `bin/web-e2e/shots/`.

### U10. Admin screens: Users, Roles, Projects, Audit log, My account

- **Goal:** Admins manage users, roles and projects from the new parts, and the Audit log shows the chain state with a Verify action.
- **Requirements:** R6, R7, R13, R22, R23, R29, R48, R9 (these screens); F1; AE4, AE5, AE6.
- **Dependencies:** U3, U5, U9.
- **Files:** `web/src/screens/Users.jsx`, `Roles.jsx`, `Projects.jsx`, `Audit.jsx`, `Account.jsx`, `web/src/screens/admin.css` (new), `web/src/lib/admin.js`, `web/src/lib/admin.test.js`, `web/src/lib/grants.js` (new), `web/src/lib/grants.test.js` (new), `web/e2e/flows/admin.spec.js`.
- **Approach:**
  1. Users: list with one row action and an overflow menu; create and edit in a side sheet with role and project pickers; disable, enable and password reset.
  2. Roles: list with the Admin lock reason, the editor of R23 showing menus, screens and actions from `GET /api/permissions` with a scope choice per ownable grant and a reach summary; clone and delete; refusals show the server's message. Ticking an action also ticks its area's view permission at the same scope, and clearing the view clears the area's actions, because `access` hides everything in an area whose view the role lacks.
  3. Projects: list and create.
  4. Audit log: the R48 header and Verify; filters move into the toolbar.
  5. `admin.spec.js` keeps only these screens; its token, connection, environment and dashboard tests move to U11, U14 and U13.
- **Patterns to follow:** `rolesForm` and `rolesBody` in `web/src/lib/admin.js`; `ShownOnce` in `web/src/ui/Copy.jsx`.
- **Test scenarios:**
  - `grants.js` groups the catalogue by area and screen and summarises a grant set as the screens it reaches.
  - A role name "Contractor" proposes id `contractor`.
  - `grants.js` adds `runs.view` at Own when `runs.cancel` is ticked at Own, and clearing `runs.view` clears `runs.cancel`.
  - Covers F1. In the browser, an admin clones Own as Contractor without `runs.stage.start`, assigns it in `web`, and the contractor's sidebar then shows only the Own screens.
  - Covers AE4. Assigning a role with a permission the caller lacks shows the server's message naming it, and the sheet stays open.
  - Covers AE5. Setting the last Admin's global role to Viewer shows the last-Admin message and changes nothing.
  - Covers AE6. Deleting Release Manager while `production` names it shows the check in the refusal.
  - The Admin role shows why it cannot be edited (R22).
  - Creating a project on Projects adds it to the project switcher.
  - Verify on the Audit log shows "Verified" with the count and head.
  - The Users screen shows no row of three or more bordered buttons.
- **Verification:** `admin.spec.js` passes and these screens' screenshots exist in both themes.

### U11. Agents screens: Pools and agents, Tokens, Robots

- **Goal:** Tokens and Robots are separate screens with pickers instead of typed lists, and Robots carry their warning, rotation and agent list.
- **Requirements:** R6, R7, R9 (these screens), R33-R39; F2; AE8.
- **Dependencies:** U4, U9.
- **Files:** `web/src/screens/Agents.jsx`, `Tokens.jsx`, `Robots.jsx`, `web/src/screens/agents.css` (new), `web/e2e/flows/agents.spec.js`.
- **Approach:** The create sheets use the U9 multi-select for pools (at least one) and `project/environment` entries; auto-create appears on Tokens only. Robots show the R39 warning on the screen and in the sheet, Rotate shows the new value once, Revoke confirms by name, and a robot's detail lists its agents through `registeredBy`.
- **Patterns to follow:** the existing token list and `ShownOnce` flow in `web/src/screens/Tokens.jsx`.
- **Test scenarios:**
  - Covers AE8. The Tokens sheet refuses 400 days; the Robots sheet has no expiry field and a created robot shows "Never expires".
  - The pool field offers only existing pools and refuses to submit with none chosen.
  - Auto-create is absent from the Robots sheet.
  - Covers F2. Creating a robot shows its value once and the warning; rotating shows a new value once.
  - A robot's detail lists the agents it registered.
  - Revoking a token or a robot names it in the confirmation.
  - The existing "spare-01 shows Offline" flow still passes.
- **Verification:** `agents.spec.js` passes and these screens' screenshots exist in both themes.

### U12. Guide and Tasks screens

- **Goal:** Guide renders every task page and reference from blocks with search and filters, and Tasks lists installed tasks with links into the Guide.
- **Requirements:** R9 (these screens), R49-R54, R58; F4; AE14, AE15.
- **Dependencies:** U6, U9.
- **Files:** `web/src/screens/Guide.jsx`, `web/src/screens/Tasks.jsx`, `web/src/screens/guide.css` (new), `web/src/lib/guide.js` (new), `web/src/lib/guide.test.js` (new), `web/e2e/flows/guide.spec.js` (new).
- **Approach:** The Guide home groups tasks by category with tier, availability and text filters; a page maps each block to a React element with every string as text (R54), and Guide links navigate inside the SPA. Tasks keeps the installed-task table with a Guide link per row (R53).
- **Patterns to follow:** `Table` and `Tabs` in `web/src/ui/`; the router's `navigate`.
- **Test scenarios:**
  - `guide.js` filters by tier, by availability and by text over name and purpose, and groups by category in README order.
  - Covers F4. Searching "copy" finds FileCopy@1 marked Available; its page shows the inputs table; its link to variables opens inside the Guide.
  - Covers AE14. DotNetCli@1 shows "Not in v1: after the v1 core"; Tasks lists FileCopy@1 with a Guide link and not DotNetCli@1.
  - Covers AE15. The migration task-map link shows as plain text, not a link.
  - Text that looks like markup on a page appears as text.
- **Verification:** `guide.spec.js` passes and the Guide and Tasks screenshots exist in both themes.

### U13. Delivery screens with approvals on the run page

- **Goal:** Pipelines show Recent, All and Runs with folders, the pipeline page shows its Runs, Stages, Branches and Analytics, and approvals are decided on the run page with the Dashboard listing what waits for the user.
- **Requirements:** R6, R9 (these screens), R59-R75, R82-R86; F5, F6; AE16, AE17, AE19, AE21, AE22, AE23.
- **Dependencies:** U7, U8, U9.
- **Files:** `web/src/screens/Dashboard.jsx`, `Pipelines.jsx`, `Pipeline.jsx`, `Run.jsx`, `QueueDialog.jsx`, `web/src/screens/run/Summary.jsx`, `run/StageGraph.jsx`, `run/Jobs.jsx`, `run/Review.jsx` (new), `web/src/screens/delivery.css` (new), `web/src/lib/run.js`, `run.test.js`, `web/src/lib/dashboard.js`, `dashboard.test.js`, `web/src/lib/queue.js`, `web/src/lib/pipelines.js` (new), `web/src/lib/pipelines.test.js` (new), `web/src/ui/DeployedGrid.jsx`, `web/src/ui/RunRef.jsx`; once `Dashboard.jsx` and `StageGraph.jsx` no longer import them, delete `web/src/ui/ApprovalDialog.jsx`, `web/src/screens/Approvals.jsx`, `web/src/lib/roles.js` and `web/src/lib/roles.test.js`; flows `web/e2e/flows/pipelines.spec.js`, `approvals.spec.js`, `retry.spec.js`, `failing.spec.js`, `logs.spec.js`, `redeploy.spec.js`, `deployed.spec.js`.
- **Approach:**
  1. Pipelines tabs per R59-R62; the All tree and Recent order come from the full pipeline list. `shortcut: Recent and All read every page of the pipeline list, add server-side recent order and folder paging when a project passes about 500 pipelines (TD-94)`.
  2. Pipeline page per R63-R70, with Move and the folder picker in sheets.
  3. Run page per R71-R73 and R82-R86: dependency columns joined by lines, expandable stage cards (a button with `aria-expanded`) with no rerun control, the banner, and the Review side panel reading `runId`. In the panel, an approval with `canApprove: false` shows its progress read-only, with no comment box and no Reject or Approve buttons. At narrow widths the graph scrolls inside its own region, as `Table` does below 640px, so the page never scrolls sideways (R8).
  4. Dashboard panel per R85 reads `decidable=true`; its other panels keep their data and restyle.
- **Patterns to follow:** `usePoll` intervals (R74); the existing `StageGraph` and `Jobs` components; `everyPage` in `web/src/lib/dashboard.js`.
- **Test scenarios:**
  - Covers AE16. `pipelines.js` builds `web` holding `frontend` holding `site`, `api` under `web`, and `tools` at the root.
  - Recent order sorts pipelines with runs by newest run and leaves out pipelines without runs.
  - `run.js` places stages in dependency columns and words the banner for one and for several approvals, actionable or not.
  - Covers AE17. The Runs tab shows "20261023.2 • Fix the build", and a run without a stored message shows the build number alone.
  - Covers F5. From Recent, the pipeline's Stages tab, Branches tab and a failed stage card reach the failing job.
  - Covers AE19. A failed stage card lists its jobs with result and duration, shows "Failed" and offers no rerun; Run new is available.
  - Covers AE21. rm.lee sees "1 approval needs your review before this run can continue to production" with Review; dev.tan sees "Waiting for 1 approval before production" without it.
  - Covers F6. rm.lee approves with a comment from the panel; the banner clears on the next poll and the decision shows in the panel's decided list.
  - Covers AE22. A second approver rejecting an approval already approved sees "no longer pending" in the open panel.
  - Covers AE23. The Dashboard item shows 2 for rm.lee and its panel links both runs.
  - Moving a pipeline to another folder shows it under that folder in All.
  - The retry, failing, logs, redeploy and deployed flows pass against the new screens.
- **Verification:** the delivery flows pass and the Dashboard, Pipelines, pipeline page and run page screenshots exist in both themes.

### U14. Environments, Connections and Library screens

- **Goal:** Each environment has a page with Deployments, Approvals and checks, and Resources, and Connections and Library use the new parts and pickers.
- **Requirements:** R6, R7, R9 (these screens), R87-R92; AE24, AE25.
- **Dependencies:** U8, U9.
- **Files:** `web/src/screens/Environments.jsx`, `Environment.jsx`, `ChecksEditor.jsx`, `Connections.jsx`, `Library.jsx`, `web/src/screens/settings.css` (new), `web/src/lib/checks.js`, `web/src/lib/checks.test.js`, `web/e2e/flows/environments.spec.js` (new), `web/e2e/flows/settings.spec.js` (new).
- **Approach:** The environments list shows each environment's latest deployment (R87); the page carries the R88 tabs. Approvals and checks renders the R91 table and edits through the existing checks editor and API (R92). Connections and Library move create and edit into sheets. The environment and connection tests that U10 removes from `admin.spec.js` move into the two new flows.
- **Patterns to follow:** `web/src/lib/checks.js` and `ChecksEditor.jsx`; resource tag editing in `Environment.jsx`.
- **Test scenarios:**
  - `checks.js` gives each check its display name, type, timeout or dash, and details; five approver users show four initials and "+1".
  - Add new offers only the kinds the environment lacks.
  - Covers AE24. Environments shows `staging` as "Succeeded, 20261023.1 on inbox" and `qa` as "Never deployed"; the `staging` Deployments tab lists that deployment first.
  - Load more adds the next 50 deployments.
  - Covers AE25. A Viewer sees both checks in order with no Add new, Edit or Delete; an admin sees Add new offering Required template and Exclusive lock.
  - Resource tag edit and remove still work.
  - A connection is created from a sheet and appears in the list.
- **Verification:** the environment and settings flows pass and these screens' screenshots exist in both themes.

### U15. Documentation, tech debt and full verification

- **Goal:** Every changed rule, route and screen is documented, every shortcut has its row, and the whole milestone passes every gate.
- **Requirements:** R47, R77, R79, R80; Success Criteria.
- **Dependencies:** U1-U14.
- **Files:** `docs/security.md`, `docs/configuration.md`, `docs/api/rest.md`, `docs/web-ui.md` (every section but 19), `docs/environments-and-approvals.md`, `docs/runbooks/approve-production-release.md`, `docs/tech-debt.md`, `docs/architecture.md` (section 11 monitoring), `internal/server/api/matrix_test.go`.
- **Approach:**
  1. docs/security.md per R47 and R77. The chain limit names the full boundary. The server's own database credential owns `audit_log` and its trigger, because `serve` applies migrations, so that credential can disable the trigger like a superuser can. INSERT stays allowed, so the chain proves that sealed rows were not edited or deleted, not who wrote them. An anchor covers rows only up to its sequence. After a restore, verify against the newest head line logged before the backup was taken. The threat model also gains the Own limit that U2 writes into docs/rbac.md. docs/configuration.md gains "Upgrading to M14b (migration 0011)", following the 0010 section: back up first, because 0011 drops `role_permissions` and `permissions` and a rollback means restoring; stop old replicas first; expect a pause while the backfills scan `audit_log`. docs/api/rest.md for every new or changed route; docs/web-ui.md per R79; docs/environments-and-approvals.md section 7 and the approval runbook for the run-page flow.
  2. docs/tech-debt.md resolves TD-77, the stage-strip half of TD-76, the run filter of TD-81 and the two TD-82 parts, and adds TD-92 to TD-96 with their `shortcut:` comment locations.
  3. docs/architecture.md section 11 gains the monitoring of ADR 0022: unsealed row age, verify result, robot registrations per hour, `escalation` and `last_admin` denials.
  4. The matrix test adds the last catalogue assertion: every permission except `dashboard.view`, `projects.view` and `tasks.import` guards at least one route.
  5. Review the screenshots against the Success Criteria and fix any screen that breaks them.
- **Test scenarios:**
  - The catalogue-coverage assertion fails when a catalogue permission guards no route and is not one of the three screen permissions.
- **Verification:** every Verification Contract gate passes, and every `shortcut:` comment in the diff has its docs/tech-debt.md row.

---

## Verification Contract

| Gate | Command | Proves | Units |
|---|---|---|---|
| Test services | `scripts/testdb.sh start` (PostgreSQL 16 and SeaweedFS on tmpfs, network `pipelines-dev`) | Database and object-store tests run instead of skipping | all Go units |
| Go tests | `MSYS_NO_PATHCONV=1 scripts/dev.sh make test` | Unit, store, API, matrix, migration equivalence, owner, auditchain, Guide, CLI, brand, SPDX and licence tests | U1-U8, U15 |
| Go lint | `MSYS_NO_PATHCONV=1 scripts/dev.sh make lint` | `go vet` and staticcheck | U1-U8, U15 |
| Focused Go tests | `MSYS_NO_PATHCONV=1 scripts/dev.sh go test ./internal/server/<package>/ -run <Test>` | A unit's own tests while it works | U1-U8 |
| Web build | `scripts/web.sh build` | `node --test` over `web/src/lib/*.test.js`, then the esbuild bundle into `web/dist` | U9-U14 |
| Browser flows | `scripts/web.sh e2e` or `scripts/web.sh e2e flows/<file>.spec.js` | Every flow in the pinned Playwright image; screenshots in `bin/web-e2e/shots/` | U9-U15 |

Every data directory a check creates stays under `bin/`. Browser-flow runs are serialised (KTD11).

---

## Definition of Done

Global:

- Every Verification Contract gate passes on the final tree, with the test services running.
- The Success Criteria hold: the section 19 review is written, the screenshots in both themes show no row of three or more bordered buttons and no free-text field for an existing object, the tests named there pass, and the flows that used the inbox approve from the run page.
- No new Go module, npm package or font file; the CSP in `web/embed.go` is unchanged.
- No third-party CI product name outside `docs/migration/` and `internal/server/gitprovider/kinds.go`.
- Every new file carries its SPDX header; every shortcut has its comment and a docs/tech-debt.md row (KTD14).
- No stub, interim `owned=false` call, dead code or abandoned attempt is left in the diff.
- The work is committed and pushed to `origin main`.

Per unit:

| Unit | Done when |
|---|---|
| U1 | The migration applies to an 0010 database and its store tests pass |
| U2 | The matrix and migration equivalence tests pass, and docs/rbac.md matches the matrix test |
| U3 | Role and user tests pass, including AE4-AE6 and the concurrent-demotion case |
| U4 | Robot, token and registration tests pass, including AE8-AE10; docs/agents.md describes robots |
| U5 | Chain, sealer, verify and CLI tests pass, including AE11-AE13 |
| U6 | Every Guide page parses and the page count test passes |
| U7 | History and Own tests pass, including AE1, AE2, AE16-AE18 |
| U8 | Approval, environment and settings tests pass, including AE21-AE24 |
| U9 | The design plan and review are in section 19; build, smoke and login flows pass |
| U10-U14 | Their flows pass and their screenshots exist at both widths in both themes |
| U15 | Every document named in R76-R80 is updated and every gate passes |
