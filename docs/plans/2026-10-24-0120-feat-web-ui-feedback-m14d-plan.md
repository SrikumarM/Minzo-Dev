---
title: M14d web UI feedback changes - Plan
type: feat
date: 2026-10-24
topic: web-ui-feedback-m14d
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-plan-bootstrap
execution: code
---

# M14d web UI feedback changes - Plan

## Goal Capsule

- **Objective:** After M14d, people who use the web UI after the M14c demo can do what they asked for without friction. Names can be typed in any case, Pools and Agents are separate tabs, an expired registration token is renewed in one click under the same value, menus and lists close when you click away and sit where you expect, projects are chosen from the sidebar, the sidebar collapses, pipelines can be grouped in folders made on their own, the Tasks screen is gone, and every screen can be shown filled with sample data.
- **Means:** one shared overlay layer and one dialog (KTD3, KTD4), a server edge that resolves names in any case (KTD1), and four small server additions: migration 0012, a renew route, folder records and a guarded `seed-demo` command (KTD2, KTD7 to KTD9). ADR 0025 owns these choices.
- **Product authority:** the user's ten numbered requests, quoted in Problem Frame. Where this plan is silent, ADR 0025 wins on architecture, docs/web-ui.md sections 1 to 18 and 20 win on screen behaviour, and section 19 wins on look.
- **Authority hierarchy:** R-IDs win on behaviour. KTDs win on mechanism within their cited Rs. A unit overrides neither. docs/rbac.md and docs/api/rest.md are checked by Go tests against the code, so a route or permission without its row fails the build.
- **Open blockers:** none. The working tree already holds ADR 0025, the docs/architecture.md ADR row and TD-112 to TD-116 (uncommitted); they are part of this milestone's commit.
- **Stop conditions:** stop and report, without working around it, when a change would need a CSP change in `web/embed.go`, a dependency outside docs/architecture.md section 4 and ADR 0024's list, or host Node; when an exact-match SQL site cannot sit behind the edge canonicaliser (ADR 0025 names the fallback of folding that one name type to lowercase, which needs the user's decision); or when migration 0012 would touch more than the three name constraints, the folders table and the grants it copies.
- **Execution profile:** four waves of units with disjoint files (U1 to U8), Go and JavaScript lanes in parallel inside a wave. Go and JavaScript build and test only through the pinned images, `MSYS_NO_PATHCONV=1 scripts/dev.sh` and `scripts/web.sh`. The tree is green after each wave.
- **Who finishes and ships:** `ce-work` executes the Planning Contract. After U8's final gate passes, the work is committed and pushed to `origin main`, as the user directed.

---

## Product Contract

### Summary

M14d changes ten things in the web UI and the four server pieces they need. Names ignore case in lookup and uniqueness. Pools and Agents become two tabs. A registration token can be renewed. Every menu and select closes on an outside click, and every list and form opens inside the viewport, forms centred. Projects move from a select at the top to the first sidebar category. The Tasks screen goes. Sidebar categories and the whole sidebar collapse. Pipelines get a New folder button backed by real folders. A guarded command fills a development database with sample data.

### Problem Frame

The user looked at the M14c UI and sent ten requests, kept in their own words so the intent survives:

1. "app support mix case sensitive like Project, PROJECT"
2. "pool and angents i want tabs menu style not in sinlge page current style"
3. "tokens support renewal option aswell like if expire to next day if i renew automatically extended the expire date and keep same domain"
4. "open menu close if click outside of foucs current logic is must click right button change this logic"
5. "if click dropdown alignment is break fix this issue and every popup windows open centerally not right side"
6. "projects side bar menu move to top and top project dropdown memu remove it . above moved sidebar menu keep under new projects category"
7. "#/tasks - remove this page if not need or not important page"
8. "in side bar menu category add collapes and expand like dropdown and overall sidebar menu also support collapse"
9. "in pipeline page add new folder button"
10. "add sample data's all category and all menu possible places"

The screenshots show the causes. The select list opens inside the dialog body and is pushed or clipped (the "Role in project" list floats mid-form). Forms open as a right-hand side sheet. Pools and Agents stack on one page. The project select sits above the menu while Projects hides under Administration. An empty pipeline project offers no way to make a folder. A token expires with no way to extend it, so the user must issue a new value and tell every agent host.

Today names are lowercase only by regex, folders exist only as text on a pipeline, and the only seed code is a Go test that needs real agents. So three requests (names, renew, folders) and the demo data need server changes that M14c did not allow. ADR 0025 records them.

### Key Decisions

- KD1. **Names keep the case typed and are unique and looked up without case.** The server resolves any case to the stored spelling once, at the edge. Folding to lowercase on input is the recorded fallback. Governs R1, R2, R3, R4.
- KD2. **Renewal sets the expiry to now plus the chosen days and changes nothing else.** The token's value, pools, environments and use count stay. Governs R8, R9.
- KD3. **Pools and Agents are two routes with one tab strip of links, and one sidebar item.** Governs R6, R7.
- KD4. **The Tasks screen is removed; its API and permissions stay.** The Guide home already lists every task. Governs R20.
- KD5. **A folder is a record the user can create before any pipeline uses it.** Governs R21, R22, R23, R24.
- KD6. **Sample data comes from a separate command that refuses to run against real work.** Never from `serve` or a migration. Governs R25, R26, R27, R28.
- KD7. **The dialog is the only modal and it is centred.** The side sheet is removed. Governs R14, R15.
- KD8. **Projects are links in the first sidebar category; the top select goes.** Governs R16, R17.

### Actors

- A1. An administrator who holds every permission at All scope.
- A2. A user whose role grants renew or folder permissions only at Own scope, so they act on what they created.
- A3. A viewer who holds neither renew nor folder permissions and only reads.

### Requirements

**Names (request 1)**

- R1. A project, pool, environment, pipeline folder segment or role id may be typed in any case from `A-Za-z0-9._-` (starting with a letter or digit, up to 64 characters). A project, pool, environment and folder keep the case typed; a role id is folded to lowercase and the role's name carries the display case.
- R2. These names are unique under case folding. A second name that differs only by case is refused with `409` and the words "names ignore case". Existing names and rows are unchanged and cannot collide.
- R3. Wherever a caller types one of these names, any case reaches the same object and the answer shows the stored spelling: in paths, `project` parameters and bodies, agent registration, token pools and environments, plan `pool:` and `environment:` values, and user role assignments. A project in another case in a path is permission-checked as the stored project.
- R4. The SPA replaces a project path typed in another case with the stored spelling before any screen reads it, searches ignore case, and the name hint says names ignore case. A remembered last project in another case still lands.
- R5. A new or changed role name that equals another role's name under case folding is refused with `409`. Existing duplicates are left alone.

**Pools and agents (request 2)**

- R6. `/agents` and `/pools` are separate pages with one strip of two links above both. The sidebar has one item, "Pools and agents", current on either page. A pool row links to `/agents?pool=<name>`.
- R7. `/agents` is the default tab. When the caller cannot view agents the item points at `/pools`. A tab shows only when its view permission is held, and a direct visit without it shows the server's refusal as today.

**Token renewal (request 3)**

- R8. `POST /api/regtokens/{id}/renew` with `days` from 1 to 365 sets the token's expiry to now plus those days and writes nothing else. The same `rt_` value then registers agents again, with the same pools, environments, settings and use count.
- R9. Renewal works on an expired token that was not revoked and on an active one, and is refused when the new expiry would not be later than the current one (`400`, "renewal must extend the token"), when `days` is out of range (`400`), when the token is revoked (`409`), and for a robot id or an id outside the caller's reach (`404`).
- R10. The permission is `regtokens.renew`, held by every role that holds `regtokens.revoke` at the same scope, so a creator can renew their own token at Own. Each renewal writes an audit row `regtoken.renew` with the old and new expiry.
- R11. The Tokens screen shows Renew in a token's overflow menu when the caller holds the permission and the token is not revoked. A centred dialog offers 7, 30, 90 and 365 days (30 selected), shows the new date, says so when the token is used up, and the toast names the date.

**Menus, lists and popups (requests 4 and 5)**

- R12. Every menu, select, multi-select and popover closes on a pointer-down outside it, when focus leaves it, on Escape, and when the user navigates. Escape inside a list inside a dialog closes the list and leaves the dialog open. A click on the trigger toggles it.
- R13. A select or menu list is as wide as its field or trigger, is never clipped or pushed by a dialog body, stays inside the viewport at 1280 and 360 pixels, and opens above the field when there is more room there.
- R14. Every form and confirmation opens as a centred modal dialog, in three widths (440, 560 and 720 pixels by purpose). The right-hand side sheet no longer exists.
- R15. Below 640 pixels a form dialog fills the screen and a confirmation stays a centred card. The focus trap, the busy lock, focus return to the opener, and reduced motion keep working.

**Sidebar (requests 6 and 8)**

- R16. The sidebar's first category is Projects. It lists the caller's projects as links, marks the current one, and ends with an "All projects" link to the manage screen when the caller can view projects. With more than 8 projects it lists the current one, the first 7 others in name order and "All projects (N)". A caller who cannot view projects sees every project in a scrolling list. The top project select is gone, and a project page's header shows the project name above its title.
- R17. The current project is the one in the URL, else the remembered one while it is still listed, else the first listed. Choosing a project opens that project's Dashboard.
- R18. Each labelled category is a disclosure button with `aria-expanded` that opens and closes its list, and its state is remembered in the browser.
- R19. On screens 900 pixels wide or more the whole sidebar collapses to an icon rail and expands again, remembered in the browser. Rail items keep their accessible names and tooltips. The phone drawer is unchanged. The page still renders when browser storage is unavailable.

**Tasks (request 7)**

- R20. The Tasks screen, its sidebar item and its route are removed, and `/tasks` opens the Guide. `GET /api/tasks`, `tasks.view` and `tasks.import` stay.

**Folders (request 9)**

- R21. The Pipelines page has a New folder button for a caller who may create folders. It makes a folder by path (`web/frontend`), which exists before any pipeline uses it, shows in the tree and in the folder picker, and survives a reload.
- R22. The permissions are `pipelines.folders.create` (follows `pipelines.create`) and `pipelines.folders.delete` (follows `pipelines.move`), granted to every role that holds the nearest permission at the same scope. At Own a caller lists and deletes only folders they created.
- R23. An empty folder record can be deleted. Deleting a folder with a pipeline or a child folder below it is refused with `409 folder_not_empty`, and a folder that exists only because a pipeline uses it answers `404`.
- R24. One spelling per folder: a folder path typed in another case on create, on pipeline create or on pipeline move uses the spelling already stored, records first, then pipelines. A project holds at most 1,000 folder records. `Web` and `web` never become two tree nodes.

**Sample data (request 10)**

- R25. `ci-server seed-demo --i-understand-this-is-demo-data` writes demo data. It exits with status 2 and writes nothing unless the long flag is given, an enabled global Admin exists, the database holds no run, pipeline or project outside the `Demo-` projects, and `CI_PUBLIC_URL`, when set, names a loopback host. `serve` never reaches it.
- R26. After it runs, signed in as `demo.admin` (a seeded global Admin that shares the demo password), every list route behind a sidebar item returns at least one row: projects (mixed case on purpose), pools and agents in every state, tokens (active, expiring tomorrow, expired, revoked, used up) and robots, users and a custom role, connections, pipelines in folders (with an empty folder record), runs in every state with real plans, approvals, environments with checks and deployments, variable groups and secure files, and audit rows.
- R27. Running it twice changes nothing the second time. A scheduler pass and a watchdog pass over the seeded database leave every seeded run, dispatch and agent state as seeded, when the server runs with a long `CI_HEARTBEAT_TIMEOUT`.
- R28. The audit chain still verifies after seeding.

**Carry-over and constraints**

- R29. Every M14b and M14c behaviour survives: RBAC-driven navigation, Own scope, Tokens and Robots, the roles editor, the audit chain indicator, the Guide, polling rules, the 360 pixel layout and the focus trap. The browser flows are updated to the new markup, not weakened.
- R30. The CSP in `web/embed.go` is unchanged and the SPA writes no inline style or script. No dependency is added beyond docs/architecture.md section 4 and ADR 0024's list. The look follows the frontend-design skill and docs/web-ui.md section 19.
- R31. Documentation matches the code: docs/web-ui.md, docs/rbac.md, docs/api/rest.md, docs/configuration.md, docs/yaml-reference.md, docs/agents.md, docs/architecture.md, docs/tech-debt.md and docs/roadmap.md. New tech debt takes ids from TD-117, because ADR 0025 holds TD-112 to TD-116.

### Key Flows

- F1. Renew an expired token
  - **Trigger:** an administrator opens Tokens and sees a token with state Expired.
  - **Actors:** A1, A2
  - **Steps:** open the row's overflow menu, choose Renew, keep 30 days, confirm; the state becomes Active and the toast names the date.
  - **Outcome:** the old `rt_` value registers an agent again.
  - **Covered by:** R8, R9, R10, R11
- F2. Choose a project
  - **Trigger:** a user opens the app.
  - **Actors:** A1, A3
  - **Steps:** the Projects category lists their projects; they click one; its Dashboard opens with the project name above the title; they collapse Delivery and then the whole sidebar.
  - **Outcome:** a reload restores the collapsed state.
  - **Covered by:** R16, R17, R18, R19
- F3. Pick from a list inside a form
  - **Trigger:** a user opens New user and the Role in project select.
  - **Actors:** A1
  - **Steps:** the list opens under the field at the field's width inside the viewport; they click elsewhere in the dialog; the list closes and the dialog stays; they open it again and press Escape.
  - **Outcome:** the dialog is still open and centred.
  - **Covered by:** R12, R13, R14
- F4. Create and delete a folder
  - **Trigger:** an empty project's Pipelines page.
  - **Actors:** A1, A2
  - **Steps:** New folder, type `Web/Frontend`, create; the folder shows in the tree and in New pipeline's folder picker; delete it from the tree.
  - **Outcome:** the folder is gone after a reload.
  - **Covered by:** R21, R22, R23, R24

### Acceptance Examples

- AE1. **Covers R1, R2.** Given a project `web` exists, when an administrator creates `Web`, then the answer is `409` with "names ignore case"; when they create `Mixed-Case`, it is stored and shown as typed.
- AE2. **Covers R3, R4.** Given a project stored as `Mixed-Case`, when a user opens `/p/MIXED-CASE`, then the address becomes `/p/Mixed-Case`, the Dashboard loads, and the same call with the upper-case project returns the same status and body as the stored spelling on every project route.
- AE3. **Covers R3.** Given a pool stored as `linux` and an environment `staging`, when an agent registers into `Linux` and a pipeline names `environment: Staging`, then the agent joins the stored pool and the run's job records `staging`.
- AE4. **Covers R6, R7.** Given a caller who can view agents and pools, when they open Pools and agents, then the Agents tab is current; when they open Pools, the same sidebar item stays current and the pool's agent count links to `/agents?pool=`.
- AE5. **Covers R8, R9, R10.** Given a token that expired yesterday, when it is renewed for 30 days, then its expiry is about 30 days ahead, the old value registers an agent, and its use count is unchanged. Given a revoked token the answer is `409`, given a robot id `404`, given `days` 366 `400`.
- AE6. **Covers R10.** Given a user who holds `regtokens.revoke` at Own and created token T, when they renew T it works; when they renew another user's token the answer is `404`.
- AE7. **Covers R12.** Given an open overflow menu, when the user presses the pointer anywhere outside it, or tabs away, or presses Escape, then it closes and focus returns sensibly; a click on its button while it is open closes it.
- AE8. **Covers R12, R13.** Given a select inside a dialog, when the list opens, then it is as wide as the field, fully inside the viewport at 360 pixels, and not clipped by the dialog body; on a short viewport it opens above the field; Escape closes it and leaves the dialog open.
- AE9. **Covers R14, R15.** Given any form dialog at 1280 pixels, its centre is within 2 pixels of the viewport centre; at 360 pixels a form fills the screen and a confirmation is a centred card.
- AE10. **Covers R16, R17.** Given 3 projects, the Projects category lists them and "All projects"; given 9 projects, it lists the current, 7 others and "All projects (9)"; there is no project select in the sidebar.
- AE11. **Covers R18, R19.** Given the user collapses Delivery and turns the rail on, when they reload, then both states persist; given storage is disabled, every category is open and the rail is off with no error.
- AE12. **Covers R20.** Given any caller, when they open `/tasks`, then the Guide home opens, `FileCopy@1` is listed there, and the sidebar has no Tasks item.
- AE13. **Covers R21, R23, R24.** Given an empty project, when New folder creates `Web/Frontend` and then `web/frontend/api`, then the tree shows one `Web` node (stored spelling), deleting `Web/Frontend` is refused while `api` is below it, and deleting `api` then `Frontend` succeeds.
- AE14. **Covers R25.** Given a database with a run in a non-demo project, or no Admin, or a remote `CI_PUBLIC_URL`, or no long flag, the command exits 2 and the database is unchanged.
- AE15. **Covers R26, R27, R28.** Given a fresh database with an admin, when `seed-demo` runs twice, then the second run reports "already seeded", every sidebar list route returns rows as `demo.admin`, `audit verify` passes, and one scheduler and watchdog pass leaves the seeded states unchanged.

### Outstanding Questions

- Whether `seed-demo`'s four guards (R25) are enough against a freshly bootstrapped real database, which has an Admin and no projects and so passes them; stricter guards would need a rule that tells a demo database from a new real one. Default: keep the guards ADR 0025 settled and rely on the long flag, the documentation warning and the loopback check; this does not block planning or implementation.

### Success Criteria

- Every one of the ten requests can be shown in the running UI with the demo data in place, and the user confirms the result against their own screenshots (the Pools and agents page, the clipped Role in project list, the side sheet, the project select above the menu, the Pipelines header).
- A user who types `Platform` when `platform` exists sees it refused as a duplicate, and any project URL works in any case.

### Scope Boundaries

**Deferred for later** (recorded as tech debt in ADR 0025, planned for H2):

- Folder rename, move and deleting a folder that holds pipelines (TD-113).
- Names that can be renamed, which needs the stored text copies rewritten (TD-114).
- A unique index on role names (TD-115).
- Resetting a token's use count on renewal (TD-116).
- One seed path shared by the e2e harness and `seed-demo` (TD-112).

**Outside this plan:**

- Automatic renewal before expiry and expiry reminders (the approval notification work, TD-11).
- Removing `tasks.view`, `tasks.import` or `GET /api/tasks`.
- Per-account sidebar state; the state is per browser by the user's request for browser storage.

**Considered and not built:**

- A reset option for `seed-demo`. Audit rows cannot be deleted, so a reset would be partial; dropping the database is the reset. Build it if the demo database is expected to be reused for many cycles.
- A browser flow over the demo data (`demo.spec.js`). The list-route test in U4 proves each sidebar list returns rows, and the screens render the same lists the other flows exercise. Build it if a screen breaks on demo-shaped data.
- A floating-element library or CSS anchor positioning for popovers. ADR 0024 rejects both; CSSOM placement works inside the CSP.
- A cache for the edge's project lookup. One indexed `lower()` read per request is cheap at this scale; build it if a profile shows it.
- Server-side persistence of sidebar state. Nobody asked for it.

### Sources

- ADR 0025 (docs/adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md) records every architectural choice. The M14d system design and tech-debt audit behind it live outside the repository, so every fact an executor needs from them is carried in the units below.
- docs/plans/2026-10-23-1459-feat-ui-redesign-rbac-robots-audit-plan.md holds the M14b behaviours that must survive (R7 pickers, R10 to R12 navigation, R18 to R20 Own scope, R33 to R39 tokens and robots).
- docs/plans/2026-10-23-2156-feat-web-ui-vite-tailwind-rewrite-plan.md holds the toolchain and look; docs/web-ui.md section 19 is the design plan.
- docs/tech-debt.md already lists TD-112 to TD-116.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **One edge canonicaliser; exact comparisons stay below it.** The route gate resolves `{p}` by `lower(name)` and calls `r.SetPathValue("p", stored)` before `rbac.Require`; an unknown project stays as typed so `403` or `404` follows as today. One helper (`c.project(raw)`) does the same for `project` query and body values. The other edges (agent registration, token create and `MissingTarget`, plan building in `internal/server/runs/create.go`, user role assignment) resolve the same way, so `run_jobs.environment` and `allowed_*` stay canonical. Governs R1 to R3 (ADR 0025 "Names that ignore case").
- KTD2. **Migration 0012 is one forward-only file.** It creates the three `lower()` unique indexes before dropping the three plain constraints, creates `pipeline_folders` with its `(project_id, lower(path))` index, copies the three new permissions to the roles that hold the nearest existing one at the same scope, and bumps `rbac_state.version`. It sets `lock_timeout` as 0011 does, touches no big table (TD-100), and its test asserts the default constraint names exist before and are gone after. Governs R2, R10, R22.
- KTD3. **`place()` is pure; `useDismiss` and `Popover` own the behaviour.** `lib/place.js` returns `{top, left, width, maxHeight, side}` from anchor, panel, viewport, gap, margin, align and `matchWidth`: below if it fits, else above if there is more room, else below with a clamped `maxHeight`; left clamped inside the margins. `useDismiss` closes on a capture-phase pointer-down outside every ref, on `focusin` outside, and on Escape (stopped so a dialog around it stays open); the trigger is one of the refs, so its click is its own toggle. `Popover` renders `popover="manual"` in the top layer, places itself with CSSOM writes (CSP-safe) and repositions on resize, scroll and size change. `manual` is chosen because `auto` light-dismisses on pointer-down and the trigger's click then reopens the panel, which is the select's defect today; the shell's `follow()` already closes `:popover-open` panels before navigating. Governs R12, R13.
- KTD4. **`Dialog` is the only modal and `SideSheet` is deleted.** A `size` prop (`sm` 440, `md` 560 default, `lg` 720 pixels, for the roles matrix and the Library secret editor) replaces the two layouts. Dialogs centre with `max-height: calc(100dvh - 32px)`, a header with Close, a scrolling body and a fixed footer; below 640 pixels `md` and `lg` forms are full screen, while `sm`, the confirmation size, stays a centred card at every width. The 62 references in 19 files are renamed in the same change. The focus trap, the busy lock, focus return and reduced motion are kept, and flows prove them. Governs R14, R15.
- KTD5. **The sidebar is a model with stable ids, rendered by the shell.** `lib/nav.js` groups carry an `id` (`projects`, `top`, `delivery`, `agents`, `settings`, `admin`) that keys stored state; the catalogue's screen names remain the single source for permission checks. Collapse and rail state live in one `localStorage` key (`ci.nav`, a JSON object with a version, a rail flag and the closed ids) read and written only through `lib/storage.js`, which never throws; pure helpers (`parse`, `toggleGroup`, `toggleRail`) tolerate bad JSON and unknown ids. The rail is two static class strings on the first grid column (236 and 56 pixels), never an inline style, and is ignored below 900 pixels. Governs R16 to R19.
- KTD6. **File ownership is how the waves stay disjoint.** U1 owns every server file the name rule touches, `migrations/0012_names_folders_renew.sql`, the three catalogue entries with their docs/rbac.md matrix rows, and two empty route hooks (`renewRoutes`, `folderRoutes`) wired into `api/server.go`, so U2 and U3 never edit `server.go`. U2 then U3 run as one serial Go lane because both add rows to docs/rbac.md, docs/api/rest.md and the route matrix test. U5 owns every `SideSheet` rename and runs before any other JavaScript unit. U6 owns `app.jsx`, `router.js`, `nav.js` and the screens whose route or tabs change; U7 owns Tokens, Pipelines and `lib/pipelines.js`.
- KTD7. **`seed-demo` writes through the store, with SQL only where a status must be forced.** The command lives in `internal/server/cli/seeddemo.go` over a non-test package `internal/server/demoseed` that `serve` never imports (a test checks the import graph). Run history uses `store.CreateRun` where it fits and plain `INSERT` into runs, stages, jobs, dispatches and approvals where a status or time must be set; plans come from the real compiler over demo YAML; audit rows go through `store.Audit` so the sealer chains them. Governs R25 to R28 (ADR 0025 "Seed data").
- KTD8. **Renew is one guarded update.** `UPDATE registration_tokens SET expires_at = $2 WHERE id = $1 AND kind = 'token' AND revoked_at IS NULL`; zero rows after a successful read means a revoke won the race and answers `409`. The new expiry is now plus days, never old expiry plus days, so it follows create's "within 365 days from now" rule. Governs R8, R9.
- KTD9. **One canonical-spelling function serves every folder write.** It compares each path segment under case folding with the segments of the project's folder records first, then of its pipelines' folders, takes the first spelling found, and otherwise keeps the typed one. Folder create, pipeline create and pipeline move all call it. The `shortcut:` comment for TD-113 sits in `internal/server/api/folders.go`. Governs R24.
- KTD10. **Browser flows change with the markup, through shared helpers.** `web/e2e/setup.mjs` gains one helper that opens a select and picks an option and one that asserts a dialog is centred, so a later markup change touches one file. Flows that opened "the sheet" assert by dialog role and stay; every `shot` name changes from "sheet" to "dialog". Governs R29.
- KTD11. **Design before markup.** The UI design plan below is written first and U5 to U7 follow it; U8 records what shipped in docs/web-ui.md section 19. Governs R30.

### High-Level Technical Design

The shape of the waves and of the three mechanisms that cross files. The prose in the units is authoritative where it differs.

Wave order and what each unit waits for:

```mermaid
flowchart TB
  U1[U1 names, migration 0012, catalogue] --> U2[U2 renew route]
  U2 --> U3[U3 folder routes]
  U1 --> U3
  U3 --> U4[U4 seed-demo]
  U5[U5 overlay layer, Dialog, shared libs] --> U6[U6 navigation]
  U5 --> U7[U7 Tokens and Pipelines screens]
  U2 -.flows need the route.-> U7
  U3 -.flows need the routes.-> U7
  U4 --> U8[U8 case flows, docs, final gate]
  U6 --> U8
  U7 --> U8
```

Overlay layer, who uses what:

```mermaid
flowchart TB
  Select --> Popover
  MultiSelect --> Popover
  OverflowMenu --> Popover
  Popover --> place[lib/place.js pure]
  Popover --> useDismiss
  Dialog --> useDismiss
  Popover -->|popover manual, top layer| TopLayer[above the open dialog]
```

Edge canonicalisation of a request that names a project:

```mermaid
flowchart TB
  R[request /api/projects/WEB/...] --> G[gate: lookup lower name]
  G -->|found| S[SetPathValue p = stored name]
  G -->|unknown| T[leave as typed]
  S --> Q[rbac.Require and handler with stored name]
  T --> Q
  B[project in query or body] --> H[c.project helper, same lookup]
  H --> Q
```

Where a popover opens (decision points of `place()`): below when `anchor.bottom + panel height + gap` fits the viewport; otherwise above when `anchor.top` leaves more room than below; otherwise below with `maxHeight` clamped to the room and the list scrolls. Left is `anchor.left` for start alignment or `anchor.right - width` for end alignment, then clamped to `margin` and `viewport - width - margin`. Width is the anchor's width when `matchWidth`.

Token state as the browser labels it (the server stays the judge of acceptance; `lib/admin.js` holds the function):

| State | Condition | Renewable |
|---|---|---|
| Revoked | `revokedAt` set | no |
| Expired | `expiresAt` in the past, not revoked | yes |
| Used up | `maxUses` reached, not revoked, not expired | yes (date only, TD-116) |
| Active | otherwise | yes |

#### UI design plan for the new surfaces

Written before markup, in the voice of docs/web-ui.md section 19 and its tokens. Disclosure headings keep the small semibold ink-2 label and gain a right-aligned chevron button, 32 pixel rows, visible focus; the current item keeps the filled ink style. The rail is 56 pixels, with 36 pixel icon buttons, `aria-label` and a native `title`, thin rules in place of headings, and each listed project as a letter square with its name in `aria-label` and `title`, the current one marked `aria-current` (two projects with one initial are told apart by that name). Tabs are links in the existing pill style, `aria-current="page"` filled in ink. Popover panels use the panel surface, a 1 pixel rule, the float shadow and the control radius, scroll past `maxHeight`, and match the field width. Dialogs fade in with a 4 pixel rise (none under reduced motion) over the existing scrim. The Renew dialog is a `sm` card with four segmented day presets, one line for the new date and one line for the used-up note. New folder is an `md` form with a path field and a hint that names the rules. The project name above a page title is a small ink-2 link in the page header.

### Assumptions

- A tab with no view permission is hidden, and `/agents` is the default unless the caller cannot view agents (design default, no user decision exists).
- Renew presets are 7, 30, 90 and 365 days with 30 selected, because the create form's default is 7 and its maximum 365; the server accepts any whole number from 1 to 365.
- The demo password, shared by every demo user including `demo.admin`, comes from `CI_DEMO_PASSWORD`, else is generated and printed once; `CI_MASTER_KEY` seals the demo connection secrets the way `serve` does.
- The project list in the sidebar shows all projects up to 8, which is the default the design chose for a small install.
- The flow total is 50 `test(` blocks today, not the 47 that M14c counted.
- `web/e2e/parts.jsx` exists only for the smoke flow and is renamed along with `SideSheet`.

### System-Wide Impact

- **Auth boundary:** three catalogue permissions and four routes join the matrix; the edge now rewrites `{p}` before `rbac.Require`, so a wrong rewrite would change what a role is checked against. The all-routes upper-case test is the guard.
- **Data:** migration 0012 is forward-only; an older server refuses to start after it, as with 0011, so servers upgrade before agents. Folder records are additive.
- **Audit:** new actions `regtoken.renew`, `folder.create` and `folder.delete` join the audit area filter hint and docs/rbac.md.
- **Operators:** `seed-demo` is a new command surface, documented in docs/configuration.md and the usage text only.
- **Frontend:** every screen that used `SideSheet` changes its import; the shell, router and nav change together.

### Risks and Dependencies

| Risk | Mitigation |
|---|---|
| An exact-match SQL site that is not on the edge list breaks mixed-case names | The table-driven all-routes upper-case test, plus a grep checklist in U1 for `Query().Get("project")`, body `Project` fields and `name = $1` comparisons; fallback is folding that one name type to lowercase, which needs the user (Stop conditions) |
| A file or object key built from a project or pool name on a case-insensitive disk | U1 greps key and path builders; object keys use ids as far as the audit read; git mirrors are keyed by connection |
| Moving the select into a top-layer popover changes focus inside dialogs | `overlay.spec.js` covers dialog plus select plus Escape; the keyboard model is kept |
| Demo run rows drift from the real run lifecycle after a table change | The scheduler-pass test and the list-route test fail first (TD-112) |
| The same shared files edited by two units | KTD6 ownership and the serial U2 then U3 lane |
| The Go tests need the test database | `scripts/dev.sh` joins `pipelines-dev` while `pipelines-testdb` and `pipelines-tests3` run; those containers and `pipelines-ui` are never stopped or removed |

### Deferred to Implementation

- Which exact SQL and handler sites carry a user-typed name: found by the U1 checklist, since the design lists the known edges, not every line.
- Whether `Pipeline.jsx` opens its own folder picker for Move or shares the Pipelines one; U7 reads `Pipeline.jsx` and `QueueDialog.jsx` first.
- Which config loader `seed-demo` reuses to read the database URL and master key, because `LoadServe` requires `CI_PUBLIC_URL` and the command must accept it unset.
- The harness's mixed-case project name and the folder it seeds for `case.spec.js` (U8 chooses; `Mixed-Case` is the name the acceptance examples use).

---

## Implementation Units

Waves: W1 U1 and U5 in parallel. W2 the Go lane U2 then U3, with U6 and U7 in parallel to it. W3 U4. W4 U8. A unit's flows run at the end of its wave; U7's flows need U2 and U3 landed, so they run after the Go lane finishes.

### U1. Names that ignore case, migration 0012 and the catalogue

- **Goal:** names in any case work end to end on the server, the schema for folders and the new permissions exists, and U2 and U3 have hooks to fill.
- **Requirements:** R1, R2, R3, R5, R10, R22, R30; AE1, AE2, AE3.
- **Dependencies:** none.
- **Files:**
  - Create: `migrations/0012_names_folders_renew.sql`, `internal/server/api/names_test.go`, `internal/server/api/names_migrate_test.go`, `internal/server/api/regtokens_renew.go` (an empty `renewRoutes`), `internal/server/api/folders.go` (an empty `folderRoutes`).
  - Modify: `internal/server/api/json.go`, `internal/server/api/server.go`, `internal/server/api/projects.go`, `internal/server/api/pools.go`, `internal/server/api/environments.go`, `internal/server/api/regtokens.go`, `internal/server/api/agentapi.go`, `internal/server/api/pipelines.go`, `internal/server/api/users.go`, `internal/server/api/roles.go`, the other handlers that read a `project` query or body value (`connections.go`, `variablegroups.go`, `securefiles.go`, `runs.go`, `approvals.go`, `deployments.go`), `internal/server/runs/create.go`, the matching lookups in `internal/server/store/` (`projects.go`, `pools.go`, `agents.go`, `regtokens.go`, `environments.go`, `users.go`), `internal/server/rbac/catalogue.go`, `internal/server/rbac/permissions.go`, `internal/server/rbac/rbac_test.go`, `internal/server/api/matrix_test.go` (the `exempt` list of `TestCatalogueRoutes`), `docs/rbac.md` (three matrix rows only).
- **Approach:**
  1. Rename `projectRule` to `nameRule` with the pattern `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` and update its nine uses (project, pool, environment, token pool and environment, folder segment, user role project, agent pool); keep `badName` wording and add "names ignore case" to the conflict message.
  2. Write migration 0012 as KTD2 states, with the grant copies for `regtokens.renew` (from `regtokens.revoke`), `pipelines.folders.create` (from `pipelines.create`) and `pipelines.folders.delete` (from `pipelines.move`).
  3. Add the three catalogue entries in screen order: `regtokens.renew` (Tokens, Global, ownable), `pipelines.folders.create` and `pipelines.folders.delete` (Pipelines, Project, ownable); the three docs/rbac.md matrix rows with the same grants the migration gives the built-in roles.
  4. Add the gate rewrite and the `c.project` helper (KTD1) and use it at each edge in KTD1; plan building resolves `pool:` and `environment:` to the stored spelling when the object exists and keeps the typed value when it does not.
  5. Fold a role id to lowercase on create and lookup, and refuse a new or changed role name that equals another under case folding; add the `shortcut:` comment for TD-115 in `roles.go`.
  6. Wire `s.renewRoutes()` and `s.folderRoutes()` into the table's concatenation in `server.go`; both return no routes yet.
  7. Run the checklist greps (query `project`, body `Project`, `name = $1`, `ON CONFLICT` targets on name columns, key and path builders) and record each site that needed an edge call in the test table. `registerPool` in `internal/server/store/agents.go` inserts with `ON CONFLICT (name)`, which has no matching index once 0012 drops the plain constraint, so it becomes `ON CONFLICT (lower(name))` with a `lower()` fallback lookup; the allowed-pool check in `store.Register` and the environment match in the same file compare under case folding, so an `auto_create` token that stored `Linux` admits an agent registering as `linux`.
  8. Add `rbac.RegTokensRenew`, `rbac.PipelinesFoldersCreate` and `rbac.PipelinesFoldersDelete` to the `exempt` list in `TestCatalogueRoutes`, with a comment naming U2 and U3, because the catalogue entries land before their routes.
- **Execution note:** write the all-routes upper-case test first, against the current server, and watch it fail on the project routes before adding the gate.
- **Patterns to follow:** `internal/server/api/access_migrate_test.go` for the migration test; the existing route table and `project(...)` wrapper in `server.go`; `store/owner.go` for scope queries.
- **Test scenarios:**
  - Covers AE1. Creating project `Web` when `web` exists answers `409` with "names ignore case"; creating `Mixed-Case` stores and returns it as typed; the same for a pool and an environment (`staging` then `Staging`).
  - Covers AE2. Every `{p}` route and every `?project=` route called with the upper-case project answers with the same status and body as the stored spelling (table-driven over `s.table()`).
  - Covers AE3. An agent registering into pool `Linux` joins stored pool `linux`; token create with `Linux` and `Project/Staging` stores the canonical spellings and `MissingTarget` finds them; a plan with `environment: Staging` produces `run_jobs.environment = staging`; a plan naming a missing environment keeps the typed value and fails as before.
  - Registering an agent with an `auto_create` token into a pool that does not exist, after migration 0012, creates it with the typed spelling; two concurrent first registrations create one pool; registering again as `linux` joins it; an `auto_create` token that stored `Linux` admits an agent registering as `linux`.
  - A user role assignment naming project `WEB` stores `web`; an unknown project is a `400`.
  - Role id `Deployer` is stored as `deployer`; a second role named `deployer` or `DEPLOYER` under another id is `409`; two old duplicate names already in the database are left alone.
  - Migration: build the 0011 schema with data, apply 0012, assert the three plain constraints are gone, the three `lower()` indexes exist, rows are intact, an insert differing only by case fails, the grants were copied at the same scope for a role that holds each source permission, and `rbac_state.version` increased; the migration runs twice without error through the normal applied-once check.
  - Catalogue: the entry count and ids match, `rbac.View` of `pipelines.folders.create` is `pipelines.view`, and `TestMatrixMatchesDocs` passes with the three new rows.
  - A caller holding `pipelines.create` at Own gets `pipelines.folders.create` at Own after the migration, and Viewer gets neither.
- **Verification:** `MSYS_NO_PATHCONV=1 scripts/dev.sh make test` passes, including the new tests, the docs drift tests and `TestCatalogueRoutes` through its exempt list; no route is added to `Routes()` yet.

### U2. Token renewal route

- **Goal:** `POST /api/regtokens/{id}/renew` works as R8 to R10 state, with audit and docs.
- **Requirements:** R8, R9, R10; AE5, AE6.
- **Dependencies:** U1.
- **Files:** `internal/server/store/regtokens.go`, `internal/server/api/regtokens_renew.go`, `internal/server/api/regtokens_renew_test.go` (new), `internal/server/api/matrix_test.go` (a route row, and `rbac.RegTokensRenew` leaves the `exempt` list), `docs/rbac.md`, `docs/api/rest.md`, `docs/runbooks/rotate-registration-token-and-agent-secret.md`.
- **Approach:**
  1. Add `RenewRegToken` to the store as KTD8 states, returning the token as the list shows it (no `token` field); the `shortcut:` comment for TD-116 sits here.
  2. In `regtokens_renew.go`, return the route from `renewRoutes` with `rbac.RegTokensRenew`; the handler reads the token by id and kind `token`, applies the Own check the way `revokeRegToken` does (outside the caller's scope is `404`), validates `days`, refuses a non-extending result, runs the update and the audit row in one transaction with `c.hold`, and maps zero rows to `409`.
  3. Document the route in docs/rbac.md (route table and the audit actions line) and docs/api/rest.md, add the matrix test row, and add a line to the rotate runbook that renewing keeps the value.
- **Patterns to follow:** `revokeRegToken` in `internal/server/api/regtokens.go` and `RevokeRegToken` in the store.
- **Test scenarios:**
  - Covers AE5. Renewing an active token and an expired token for 30 days sets expiry near now plus 30 days and returns the token without a `token` field; the pre-renewal `rt_` value then registers an agent, and `uses` is unchanged.
  - A revoked token answers `409 revoked`; a robot id answers `404`; `days` 0 and 366 answer `400`; a `days` that gives an expiry no later than the current one answers `400` with "renewal must extend the token".
  - Covers AE6. A caller with `regtokens.renew` at Own renews their own token and gets `404` for another user's token; a caller without the permission gets `403` through the matrix.
  - The audit row `regtoken.renew` carries the old and new expiry and the days.
  - A revoke that commits between the read and the update leaves the token revoked and answers `409`.
  - A used-up token (`uses = max_uses`) is renewed in date only and stays used up.
- **Verification:** the Go tests pass, and `TestRoutesDocumented` and `TestMatrixMatchesDocs` accept the new route and rows.

### U3. Folder records and routes

- **Goal:** folders can be created, listed and deleted as R21 to R24 state, and pipeline create and move share their spelling.
- **Requirements:** R21 (server side), R22, R23, R24; AE13.
- **Dependencies:** U1, U2 (serial lane: both edit the docs and the matrix test).
- **Files:** `internal/server/store/folders.go` (new), `internal/server/store/folders_test.go` (new), `internal/server/api/folders.go`, `internal/server/api/folders_test.go` (new), `internal/server/api/pipelines.go`, `internal/server/api/matrix_test.go` (route rows, and the two folder permissions leave the `exempt` list), `docs/rbac.md`, `docs/api/rest.md`.
- **Approach:**
  1. Store: create, list (All or only `created_by_user_id` at Own), delete, the 1,000 per project count, an "is a pipeline or child record below this path" check, and the canonical-spelling query of KTD9.
  2. API, in `folders.go`: `GET`, `POST` and `DELETE /api/projects/{p}/folders` as `folderRoutes` (delete reads `?path=` because the path holds `/`); `GET` needs `pipelines.view`, `POST` and `DELETE` the new permissions; `POST` validates the path with `checkFolder` (up to 8 segments, 255 characters, `nameRule` segments), answers `201` with the stored spelling and `409` for a duplicate under another case and `400` past 1,000; `DELETE` answers `204`, `404` for no record, `409 folder_not_empty`; audit `folder.create` and `folder.delete`; the `shortcut:` comment for TD-113.
  3. In `pipelines.go`, create and move call the canonical-spelling function on `folder`.
  4. Docs rows for the three routes and the two audit actions.
- **Patterns to follow:** the pipeline routes and `checkFolder` in `internal/server/api/pipelines.go`; the Own filter in `store/owner.go`.
- **Test scenarios:**
  - Covers AE13. `Web/Frontend` then `web/frontend/api` store with the first spelling; deleting `Web/Frontend` while `api` exists answers `409 folder_not_empty`; deleting `api` then `Frontend` answers `204`.
  - A duplicate path under another case answers `409` with "names ignore case"; an invalid segment and a ninth segment answer `400`; the 1,001st record answers `400`.
  - A pipeline created in folder `WEB` when a record `Web` exists is stored in `Web`; a pipeline moved into `web/Frontend` takes the stored spelling per segment; a folder that exists only because a pipeline uses it answers `404` on delete.
  - A pipeline in `Web/Frontend` blocks deleting the record `Web/Frontend` with `409`.
  - At Own scope, a caller lists and deletes only folders they created; a record created by another user answers `404` on delete.
  - A caller holding neither permission gets `403`; `GET` works with `pipelines.view` alone.
- **Verification:** the Go tests pass with the docs drift tests.

### U4. The `seed-demo` command

- **Goal:** one command fills a development database so every screen has rows, and it cannot be pointed at real work by accident.
- **Requirements:** R25, R26, R27, R28; AE14, AE15.
- **Dependencies:** U1, U2, U3.
- **Files:** `internal/server/demoseed/` (new package: `seed.go`, `guards.go`, `runs.go`, `access.go`, tests), `internal/server/cli/seeddemo.go` (new), `internal/server/cli/cli.go` (usage text and dispatch), `internal/server/cli/cli_test.go`, `docs/configuration.md`.
- **Approach:**
  1. The command refuses with status 2, before writing, unless all four guards of R25 hold; the guards live in `guards.go` and are unit-tested with a fake database state.
  2. Seed content, by natural key and left alone when present: projects `Demo-Shop` and `Demo-Platform`; pools `demo-linux`, `Demo-Windows` and an empty `demo-spare`; six agents (idle, busy, offline, disabled) with capabilities; tokens active, expiring tomorrow, expired, revoked and used up, and two robots (one rotated, one used); users `demo.admin` (global Admin, the account the list-route test signs in as), `demo.alice` (Developer), `demo.bob` (Release Manager in `Demo-Shop`, Viewer elsewhere), `demo.carol` (User), `demo.dave` (disabled), `demo.erin` (Own) and a custom role `demo_deployer` with mixed All and Own grants; one connection per git-host kind the product supports under the reserved `.invalid` domain with secrets sealed by `CI_MASTER_KEY`; six pipelines in `Demo-Shop` across `apps/web`, `apps/api`, `infra` and the root, three in `Demo-Platform`, and empty folder records such as `archive/2025`; per pipeline, runs in queued, running, waiting for approval, succeeded, failed and canceled with plans from the real compiler, backdated over 14 days, build numbers, branches and commit subjects filled; a few log lines per job through `store.AddLogLines` including an error line for the failed run; approvals (one pending, one approved, one rejected); environments `staging` and `Production` with approval and branch checks and deployments, and resources for one VM environment; two variable groups (one with a secret) and two secure-file placeholders; and audit rows through `store.Audit` with the real action names and `{"demo": true}` data.
  3. Seed each running or waiting run so the watchdog and scheduler leave it alone: its agent is online with a fresh heartbeat, its dispatch has a `timeout_at` far in the future, and the queued run names the empty pool `demo-spare` so no idle agent can take it.
  4. Rerun prints "already seeded" and changes nothing; runs are written only for a pipeline that has none; existing demo users' passwords are never touched. There is no reset.
  5. Add the usage text to `cli.go` and a docs/configuration.md section covering the guards, `CI_DEMO_PASSWORD`, a warning that demo accounts and audit rows cannot be removed so the command belongs on a development database only, and that the demo server starts with `CI_HEARTBEAT_TIMEOUT=720h` so agents stay live-looking. Add the `shortcut:` comment for TD-112 in the package.
- **Patterns to follow:** `internal/server/cli/bootstrap.go` for a command with a database and a one-time printed secret; `internal/server/cli/web_e2e_test.go` for how runs, approvals and sessions are built.
- **Execution note:** write the guard tests and the scheduler-pass test first; they define what "safe" means for this command.
- **Test scenarios:**
  - Covers AE14. Without the flag, without an enabled global Admin, with a run in a non-demo project, and with `CI_PUBLIC_URL=https://example.com`, the command exits 2 and the database is unchanged; with `CI_PUBLIC_URL=http://localhost:8080` and unset, it runs.
  - Covers AE15. Run twice: the second prints "already seeded" and row counts are equal.
  - As `demo.admin`, every list route behind a sidebar item (projects, pools, agents, regtokens, robots, users, roles, connections, pipelines, runs, approvals, environments, variable groups, secure files, audit) returns at least one row.
  - `audit verify` passes after seeding.
  - One scheduler pass and one watchdog pass over the seeded database, with a long heartbeat timeout, leave every seeded run, dispatch and agent state unchanged.
  - The expiring-tomorrow token renews through U2's route; the used-up token shows Used up.
  - A test fails if `internal/server/cli/serve.go` or anything it imports references `demoseed`.
  - The usage text documents `seed-demo` (the command-list drift test, if present, is updated).
- **Verification:** the Go tests pass through `scripts/dev.sh` with the test database up.

### U5. Overlay layer, one Dialog and the shared pieces

- **Goal:** every popover and modal follows one rule and one placement, the side sheet is gone, and the small shared libraries the later screens need exist.
- **Requirements:** R4 (hints and filters), R11 (token state), R12, R13, R14, R15, R19 (storage wrapper), R29, R30; AE7, AE8, AE9.
- **Dependencies:** none (the first JavaScript unit; it renames files every later JavaScript unit edits).
- **Files:**
  - Create: `web/src/lib/place.js`, `web/src/lib/place.test.js`, `web/src/lib/names.js`, `web/src/lib/names.test.js`, `web/src/lib/storage.js`, `web/src/lib/storage.test.js`, `web/src/ui/Popover.jsx`, `web/e2e/flows/overlay.spec.js`, `web/e2e/flows/dialogs.spec.js`.
  - Modify: `web/src/hooks.js` (add `useDismiss`; `usePoll` untouched), `web/src/lib/admin.js` and `admin.test.js` (token state with Renewable, renew date preview), `web/src/lib/grants.js` and its test (role id rule from `names.js`), `web/src/ui/Dialog.jsx`, `web/src/ui/Select.jsx`, `web/src/ui/OverflowMenu.jsx`, `web/src/app.css` (dialog layout and animation), every file that imports `SideSheet`: `web/src/screens/{Account,Agents,Audit,ChecksEditor,Connections,Environment,Environments,Library,Pipeline,Pipelines,Projects,QueueDialog,Robots,Roles,Tokens,Users}.jsx` and `web/src/screens/run/Review.jsx`, `web/e2e/parts.jsx`, `web/e2e/setup.mjs` (two helpers), and the existing flows in `web/e2e/flows/` for the dialog markup and screenshot names.
- **Approach:**
  1. Small pieces first: `names.js` (the pattern, its hint "Letters, digits, dots, underscores and hyphens, starting with a letter or digit. Names ignore case.", and the role id slug fold), `storage.js` (`read` and `write` that never throw), the token-state function and renew preview in `lib/admin.js`, and the two case-sensitive filters (`Projects.jsx`, `Environments.jsx` lower-case both sides); remove `NAME_HINT` from `Environments.jsx` and point `Agents.jsx`, `Environments.jsx`, `Roles.jsx` and `grants.js` at `names.js`.
  2. `place.js`, then `useDismiss`, then `Popover` (KTD3). `Select`, `MultiSelect` and `OverflowMenu` move onto `Popover`: the input keeps focus (mouse-down on options does not blur), a click or Down on the field toggles the list, `aria-controls`, `aria-activedescendant` and the roles stay, the menu keeps its keyboard model (first item, arrows, Home, End, Escape returns focus to its button, Tab closes).
  3. Merge the two `Dialog` variants into one with `size` (KTD4), delete `SideSheet`, and rename its 62 references in the 19 files. Forms get `md`; confirmations, including Renew, `sm`; the Roles matrix and the Library secret editor `lg`.
  4. Add the two helpers to `setup.mjs` (KTD10) and update existing flows: the `pick` use in `admin.spec.js` goes through the helper, "sheet" variable and screenshot names become "dialog", and flows that assumed a right-hand layout are corrected.
  5. Write `overlay.spec.js` and `dialogs.spec.js` per the test scenarios.
- **Patterns to follow:** the existing `OverflowMenu` keyboard model and CSSOM placement; `Dialog`'s focus trap and busy lock (kept, not rewritten); the pure-library-with-`node --test` shape of the other `lib/` files.
- **Execution note:** write `place.test.js` first; it is pure and fixes the geometry rules that the flows then confirm in a browser.
- **Test scenarios:**
  - `place.test.js`: below when it fits; above when below does not fit and above has more room; clamped `maxHeight` when neither fits; left clamped at both edges; `matchWidth` returns the anchor's width; an anchor partly off-screen still returns a rect inside the margins.
  - `names.test.js`: the pattern accepts `Mixed-Case` and `a.b_c-1`, rejects a leading dot, a space and 65 characters; the hint text states the same rule; the role slug folds `Deployer` to `deployer`.
  - `storage.test.js`: `read` returns null when the getter throws and when the value is bad JSON; `write` does nothing when the setter throws or the quota errors.
  - `admin.test.js`: token state for Active, Expired, Used up and Revoked, `renewable` for each, and the preview date for 30 days.
  - Covers AE7. In `overlay.spec.js`, for an overflow menu, a select on the page and a select inside a dialog: a pointer-down outside closes it, moving focus away closes it, Escape closes it, a click on the trigger while open closes it.
  - Covers AE8. The list's box is as wide as its field and inside the viewport at 1280 and 360 pixels; on a short viewport it opens above the field; Escape closes the list and leaves the dialog open.
  - Covers AE9. In `dialogs.spec.js`, a form dialog's centre is within 2 pixels of the viewport centre at 1280 pixels; at 360 pixels a form fills the screen and a confirmation is a centred card; Tab stays inside; Escape is blocked while the dialog is busy; focus returns to the opener.
  - `Projects` and `Environments` search finds `Mixed-Case` by `mixed`.
  - Every existing flow still passes after the rename; polling behaviour is unchanged (`usePoll` has an empty diff).
- **Verification:** `scripts/web.sh build` passes (node tests, Vite build and `dist.test.mjs`); `scripts/web.sh e2e` passes the updated flows and the two new ones; screenshots of a select inside a dialog and a centred form pass the look-and-fix review against section 19.

### U6. Navigation: Projects category, collapsible sidebar, Pools and Agents tabs, no Tasks

- **Goal:** the sidebar and routes work as R6, R7, R16 to R20 state.
- **Requirements:** R4 (URL canonicalisation), R6, R7, R16, R17, R18, R19, R20, R29; AE2, AE4, AE10, AE11, AE12.
- **Dependencies:** U5 (and U1 for the stored spelling the SPA canonicalises to).
- **Files:**
  - Modify: `web/src/app.jsx`, `web/src/lib/router.js`, `web/src/lib/router.test.js`, `web/src/lib/nav.js`, `web/src/lib/nav.test.js`, `web/src/ui/PageHeader.jsx`, `web/src/ui/Tabs.jsx` (add `LinkTabs`), `web/src/ui/Glyph.jsx` (chevron, panel-left, panel-right), `web/src/screens/Agents.jsx`, `web/src/screens/Projects.jsx` (each name links to its Dashboard), `web/src/screens/Run.jsx` (project eyebrow), `web/e2e/flows/{smoke,agents,guide,login,admin}.spec.js`.
  - Create: `web/src/screens/Pools.jsx`, `web/e2e/flows/sidebar.spec.js`.
  - Delete: `web/src/screens/Tasks.jsx`.
- **Approach:**
  1. `router.js`: add `pools: '/pools'`; remove the `tasks` route and map `/tasks` to `/guide` in `redirect()`; add `canonicalProject(path, projects)` (a path whose project matches only case-insensitively is replaced, history `replace`); make `landing` find a remembered project case-insensitively; keep `withProject` only if another caller needs it, else delete it with its test.
  2. `nav.js`: groups get ids (KTD5) in this order: Projects, top (Dashboard), Delivery, Agents, Project settings, Administration; Projects and Tasks leave Administration; Pools and agents `routes` are `['agents','pools']` and its link goes to `/pools` when the caller cannot view agents; add the Projects category builder (the 1, 8 and 9 project rules of R16) and the `parse`, `toggleGroup`, `toggleRail` helpers.
  3. `app.jsx`: remove the Tasks import and entry, add `pools: Pools`, apply `canonicalProject` before a screen reads the route, drop the project `Select`, render Projects first, make each labelled heading a `<button aria-expanded aria-controls>` inside its `h2` with the list `hidden` when closed, add the rail toggle and the two static column class strings, rail items with `aria-label` and `title` (each listed project is a letter square, so a project can be chosen in the rail), and keep the drawer unchanged. Read and write state only through `lib/storage.js`. `ci.lastProject` stays and is written through the same wrapper.
  4. `PageHeader` renders the project name above the title as a link to the Dashboard on project routes (from a context the shell provides); `Run.jsx` passes the run's own project.
  5. Split `Agents.jsx` into `Pools.jsx` (pool list, New pool dialog, per-pool agent counts linking to `/agents?pool=<name>`) and `Agents.jsx` (agent list, filters, capabilities dialog); both render `PageHeader` and `LinkTabs` with `aria-current="page"`, and show a tab only when its view permission is held.
  6. Update flows: `smoke.spec.js` (nav list without Tasks, with the Projects category), `agents.spec.js` (tabs and the `?pool=` link), `guide.spec.js` (`/tasks` lands on `/guide`, `FileCopy@1` listed, `DotNetCli@1` marked not available), `login.spec.js` (a remembered project in another case), `admin.spec.js` (the "joins the project switcher" flow now finds the new project in the Projects category).
- **Patterns to follow:** the current `sidebar()` builder and `Shell` for structure; `useRoute` and `navigate` in `router.js`.
- **Test scenarios:**
  - `nav.test.js`: group ids and order; the Projects category with 1, 8 and 9 projects; a caller without `projects.view` sees every project in a scrolling list; Tasks is gone; Pools and agents `href` is `/agents` or `/pools` by permission; `toggleGroup` and `toggleRail` round-trip; `parse` tolerates bad JSON and unknown ids.
  - `router.test.js`: `/pools` matches; `/tasks` redirects to `/guide`; `canonicalProject` for the exact spelling (no change), another case (replaced) and an unknown project (unchanged); `landing` with a remembered project in another case.
  - Covers AE2. Opening `/p/MIXED-CASE` ends at the stored spelling with the Dashboard loaded.
  - Covers AE4. Pools and agents is current on `/agents` and on `/pools`; a pool row's agent count opens `/agents?pool=<name>`; a middle-click opens the tab link in a new tab.
  - Covers AE10. The Projects category links work, the current project is `aria-current`, there is no project select; with 9 projects the list shows the current, 7 others and "All projects (9)".
  - Covers AE11. Collapsing Delivery and turning the rail on survive a reload; with storage disabled every category is open and the rail is off; rail items have names, and with the rail on a project square opens that project's Dashboard; the phone drawer still opens with labels.
  - Covers AE12. `/tasks` lands on the Guide, which lists `FileCopy@1`; the sidebar has no Tasks item.
  - A viewer without agents or pools permission sees neither tab and the nav hides the item (R11 of M14b holds).
- **Verification:** `scripts/web.sh build` passes; `smoke`, `agents`, `guide`, `login`, `admin` and `sidebar` flows pass; screenshots of the sidebar open, collapsed and railed at 1280 and 360 pixels pass the look-and-fix review.

### U7. Tokens Renew and Pipelines New folder

- **Goal:** the Tokens screen renews and the Pipelines page makes and deletes folders.
- **Requirements:** R11, R21, R22 (UI side), R23, R24 (UI side), R29; AE5, AE13, F1, F4.
- **Dependencies:** U5; U2 and U3 for their flows to run.
- **Files:** `web/src/screens/Tokens.jsx`, `web/src/screens/Pipelines.jsx`, `web/src/screens/Pipeline.jsx` (only if Move shares the folder picker), `web/src/lib/pipelines.js`, `web/src/lib/pipelines.test.js`, `web/e2e/flows/pipelines.spec.js`, `web/e2e/flows/tokens.spec.js` (new), `internal/server/cli/web_e2e_test.go` (seed an expired token and a token expiring tomorrow).
- **Approach:**
  1. Tokens: add Renew to the row's overflow menu, shown when `can('regtokens.renew')`, the token is not revoked and it is a token (not a robot). It opens a `sm` dialog with four segmented presets, the token's current expiry beside the computed new date from `lib/admin.js`, a used-up note, and a toast naming the date. A preset whose date would not be later than the current expiry is disabled with a one-line note, and the default is 30 days or the first extending preset; when none extends, the Renew button is disabled with that note. The button is busy-locked while the request runs, a `400` or `409` shows inline in the dialog and keeps it open, and a `409` also refreshes the list. Token state labels come from `lib/admin.js`.
  2. Pipelines: a New folder button beside New pipeline (shown with `pipelines.folders.create`), an `md` dialog with a path field and the name hint; the page loads the folder records, and `folderTree` and `folderPaths` take records plus pipelines, add each parent, merge spellings case-insensitively with the first found winning, and keep empty folders. Every folder node backed by a record shows Delete when `pipelines.folders.delete` is held, whether or not it has children, and a node that exists only through pipelines shows none; Delete opens a `sm` confirmation naming the path, and a `409 folder_not_empty` shows inline there and keeps it open. The picker used by New pipeline and Move lists records too.
  3. Harness: seed an expired token and a token expiring tomorrow in `web_e2e_test.go`, and extend the seed answer that `setup.mjs` returns.
- **Patterns to follow:** the Robots rotate confirmation for a dialog with a computed result; `folderTree` in `web/src/lib/pipelines.js`.
- **Test scenarios:**
  - `pipelines.test.js`: tree from records plus pipelines; `Web` and `web` merge to the first spelling; an empty record shows as a node; each parent is added once; `folderPaths` lists records.
  - Covers AE5 and F1. In `tokens.spec.js`, the seeded expired token shows Expired, Renew (30 days) makes it Active, the toast names the date; Renew is absent on a revoked token and on Robots; a user with Own scope sees Renew only on their own token.
  - Covers AE13 and F4. In `pipelines.spec.js` on an empty project, New folder creates `Web/Frontend`, it shows in the tree and in New pipeline's picker after a reload, `web/frontend/api` merges under `Web`, and deleting a non-empty folder shows the refusal.
  - A viewer without `pipelines.folders.create` sees no New folder button.
  - The used-up note shows for a used-up token; for an active token expiring in 200 days the 30-day preset is disabled and the first extending preset is selected; a `409` from a revoke race shows inline and refreshes the row.
- **Verification:** `scripts/web.sh build` passes; `pipelines` and `tokens` flows pass after U2 and U3; screenshots of the Renew dialog and New folder dialog pass the look-and-fix review.

### U8. Case flows, documentation, tech debt and the final gate

- **Goal:** the docs match what shipped, the remaining flow exists, the full gate passes, and the work is committed and pushed.
- **Requirements:** R29, R31; AE1, AE2 (browser side), Success Criteria.
- **Dependencies:** U1 to U7.
- **Files:** `web/e2e/flows/case.spec.js` (new), `internal/server/cli/web_e2e_test.go` (a mixed-case project and its seed answer), `docs/web-ui.md` (sections 1, 5, 9, 10, 13, 14, 16, 19 and the Contents), `docs/yaml-reference.md`, `docs/agents.md`, `docs/api/rest.md` (the name-rules paragraph), `docs/architecture.md` (confirm the ADR 0025 row), `docs/tech-debt.md` (confirm TD-112 to TD-116 and the M14d milestone row; add TD-117 onward only for a new `shortcut:` comment), `docs/roadmap.md` (an M14d entry), `docs/adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md` (committed with the milestone).
- **Approach:**
  1. Harness: seed one mixed-case project (`Mixed-Case`) and its pipeline for `case.spec.js`.
  2. `case.spec.js`: `/p/MIXED-CASE` lands on the stored spelling; creating `mixed-case` is refused with the "ignore case" message; a pool and an environment the same; search finds the project by `mixed`.
  3. Docs: section 1 (sidebar categories, rail, Projects first, no Tasks), 5 and 9 to 10 (the tabs, Tokens Renew, folders), 13 (a short note that the Tasks screen was removed in M14d and the API stays), 14 and 16 (names, the dialog), 19 (the overlay layer, centred dialog, rail and tabs as built, including every deviation from the UI design plan above); name rules in `docs/yaml-reference.md` and `docs/agents.md`; the M14d roadmap entry.
  4. Run the full gate (Verification Contract), fix what it finds, then commit and push to `origin main` with the attribution lines and the milestone message.
- **Test scenarios:**
  - `case.spec.js` as above.
  - A grep finds no current-tense mention of `SideSheet`, the side sheet, the project switcher select or the Tasks screen outside docs/plans, ADR history and the M14d notes.
  - All flows pass and each screen has screenshots.
- **Verification:** the Verification Contract passes in full.

---

## Verification Contract

| Gate | Command or check | Proves | When |
|---|---|---|---|
| Go tests and lints | `MSYS_NO_PATHCONV=1 scripts/dev.sh make test` | migration 0012, names, renew, folders, seed-demo, the docs drift tests and the licence, brand and SPDX lints (R1 to R3, R8 to R10, R21 to R28, R31) | U1 to U4, then after each wave |
| Web build | `scripts/web.sh build` | `node --test` on `web/src/lib/*.test.js`, `vite build` and `dist.test.mjs` (no inline script or style, one script, one stylesheet) (R30) | every JavaScript unit |
| One flow file | `scripts/web.sh e2e flows/<file>` | the unit's flows pass with no console error or CSP refusal | each JavaScript unit |
| All flows | `scripts/web.sh e2e` | every flow and its screenshots in `bin/web-e2e/shots/` (R29) | after each wave and at U8 |
| Polling | `web/src/hooks.js` shows only an added `useDismiss`; `usePoll` is unchanged | M14b's polling rules hold (R29) | U5, U8 |
| CSP | `web/embed.go` has an empty diff | R30 | U8 |
| Dependencies | `web/package.json` and `go.mod` have an empty diff | R30 | U8 |
| Look | the frontend-design and app-screen review of the screenshots against section 19 and the UI design plan | centred dialogs, popover alignment, sidebar and rail, tabs, density and contrast (R13 to R19, R30) | U5, U6, U7 per unit, U8 across screens |
| Containers | `pipelines-ui`, `pipelines-testdb` and `pipelines-tests3` are still running | the constraint holds | before and after each gate run |

The flows run against a database built from the harness, not the demo seed; `seed-demo` is proven by its Go tests.

---

## Definition of Done

- `make test`, the web build and all flows pass at the final gate, with no CSP refusal in any flow.
- All ten requests are met as R1 to R28 state, and the user's five screenshots are answered: no clipped list, centred forms, Pools and Agents tabs, no project select over the menu, a New folder button.
- `SideSheet`, `Tasks.jsx` and the project `Select` in the sidebar are gone; `web/embed.go`, `go.mod` and `web/package.json` have empty diffs.
- docs/web-ui.md, docs/rbac.md, docs/api/rest.md, docs/configuration.md, docs/yaml-reference.md, docs/agents.md, docs/architecture.md, docs/tech-debt.md (TD-112 to TD-116, plus any new id from TD-117) and docs/roadmap.md describe the shipped behaviour.
- No dead-end or experimental code from abandoned attempts remains in the diff.
- The work, ADR 0025 and the doc edits already in the working tree are committed and pushed to `origin main` after the final gate.
