# ADR 0025: Names keep their case and are compared without it, pipeline folders are records, expired registration tokens can be renewed, one overlay layer places every menu and modal, and a guarded command seeds demo data

> Status: Accepted for milestone M14d. Amends [ADR 0024](0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md) ("Libraries": dialogs and side sheets on native `<dialog>`, the overflow menu on the Popover API) and the M14b statement that names are lowercase ([ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md), [ADR 0013](0013-agent-registration-claims-and-liveness.md)). Builds on ADR 0021 (embedding, CSP, polling), ADR 0022 (the permission catalogue, Own scope, the audit chain, robots) and [ADR 0012](0012-sessions-tokens-and-route-permissions.md) (route permissions).

This record explains how M14d answers ten requests from the first demo of the M14c UI: names in any case, Pools and Agents as tabs, renewing a registration token, menus that close on an outside click, selects and popups that sit where they should, a Projects category at the top of the sidebar, no Tasks screen, a collapsible sidebar, a New folder button, and sample data in every screen. It covers the five decisions that are architectural, and lists the smaller ones the design document settles (route tabs, the Tasks removal, the sidebar model). It is for anyone changing `internal/server/api`, `internal/server/store`, `migrations/`, `internal/server/cli` or `web/src/ui`. The full design is in the M14d system design; the debt it paid and deferred is in [tech-debt.md](../tech-debt.md).

**Status:** Accepted (2026-10-24)

## Context

- Project, pool and environment names must match `^[a-z0-9][a-z0-9._-]{0,63}$` (`projectRule` in `api/json.go`). Their tables use a plain `UNIQUE`, which is case-insensitive only because the pattern forbids capitals. The same pattern also validates pipeline folder segments, the pools and environments a token names, and a project in a user's role assignment. A user who types `Platform` is refused. Users, pipelines, connections, variable groups, secure files and agents are already unique under `lower(name)`.
- About 20 SQL sites compare a name with `=`. Two compare a stored text copy with a name: `run_jobs.environment = env.name`, and the `project/environment` strings of `allowed_environments`. The caller's grants are keyed by exact project name (`store/owner.go`, `effective.projects[project]` in `lib/nav.js`). `rbac.Require` reads `r.PathValue("p")` for every project route.
- Every existing name is lowercase, and names cannot be renamed.
- A folder exists only as the `folder` text on a pipeline (migration 0011). The tree and the picker are built in the browser from the full pipeline list. An empty folder cannot exist.
- A registration token has `expires_at` and a SHA-256 `token_hash`; the value is shown once. Registration checks `revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`. There is no way to extend a token, so an expired one is replaced by a new value that every agent host must be told about. Robots never expire (ADR 0022). `regtokens.revoke` is ownable; `regtokens.create` is not.
- The select's list renders in normal flow inside a dialog body with `overflow-y-auto`, so it is clipped or overlaps (user screenshot). It closes only on input blur, and the wrapper's `onClick` reopens it after the blur closes it. `OverflowMenu` uses a native `popover="auto"` and its own CSSOM placement. The dialog has a `side` flag with two class strings, and 59 references to `SideSheet` in 18 screens. The CSP forbids a `style` attribute, so placement is written through CSSOM.
- The only seed code is `TestWebHarness` (`internal/server/cli/web_e2e_test.go`, 501 lines), a test that needs real agents and a fake git host. Audit rows cannot be edited or deleted by trigger (ADR 0022). `store.AddLogLines`, `store.CreateRun`, `store.CreateApproval` and `store.Audit` exist.
- Constraints: no dependency beyond `docs/architecture.md` section 4 and ADR 0024's list; Go and JavaScript build and test only in the pinned images; a migration does not backfill a big table inside the schema transaction (TD-100).

## Decision

**Names that ignore case**

- A name is stored as typed, is unique under `lower(name)`, is compared and looked up under `lower(name)`, and never changes. The pattern widens to `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` and `projectRule` is renamed `nameRule`. This applies to project, pool, environment, folder segments and role ids; the role id is folded to lowercase because it is a machine slug and the role's name carries the display case. Role names get a duplicate check in the handler, with no index (TD-115).
- Migration `0012_names_folders_renew.sql` creates `lower()` unique indexes on `projects`, `pools` and `environments (project_id, lower(name))` before it drops the three plain `UNIQUE` constraints. It cannot fail on existing data: every stored name is lowercase, so no two differ only by case, and the three tables are small.
- Names are canonicalised once, at the edge, and the code below keeps its exact comparisons. The edges are the route gate (`SetPathValue("p", stored)` before `rbac.Require`), the `project` query and body parameters, agent registration, token create and `MissingTarget`, run creation (YAML `pool:` and `environment:` resolve to the stored spelling when the object exists, so `run_jobs.environment` stays canonical), user role assignment, and the SPA (`canonicalProject` replaces `/p/PROJECT` with the stored spelling before a screen reads it). Responses echo the stored case, and a duplicate answers `409` with "names ignore case".
- The two text copies of a name (`run_jobs.environment`, `allowed_*`) stay canonical because they are written only from canonical input and names never change. This is a convention enforced by tests, recorded as TD-114.

**Folder records**

- `pipeline_folders (id, project_id, path, created_by_user_id, created_at)` with a unique index on `(project_id, lower(path))`. `pipelines.folder` stays as it is. A folder is a path: it exists while a record or a pipeline uses it, and the tree is the union of both with each parent added.
- Routes: `GET`, `POST` and `DELETE /api/projects/{p}/folders` (delete takes `?path=` because the path holds `/`). Permissions `pipelines.folders.create` (follows `pipelines.create`) and `pipelines.folders.delete` (follows `pipelines.move`), both ownable; the migration copies them to roles that hold the nearest existing permission at the same scope and bumps `rbac_state.version`. At Own, a caller lists and deletes only the records they created. Delete answers `409 folder_not_empty` when a pipeline or child record is below the path, and `404` for an implicit folder.
- One canonical-spelling function, per segment and first spelling wins (records first, then pipeline folders), runs on folder create, pipeline create and pipeline move, so `Web` and `web` are one tree node. A project holds at most 1,000 folder records.
- Rename, move, and delete of a folder that holds pipelines are not built (TD-113).

**Token renewal**

- `POST /api/regtokens/{id}/renew` with `{"days": 1..365}` sets `expires_at = now + days` and writes nothing else: the `rt_` value, hash, pools, environments, `max_uses` and `uses` stay, so the same value works again. The result must be later than the current expiry (a renewal never shortens a token). An expired token that was not revoked can be renewed; a revoked token answers `409`, and a robot id answers `404`.
- Permission `regtokens.renew`, Global-judged and ownable like `regtokens.revoke`, granted by the migration to every role that holds revoke, at the same scope. Audit row `regtoken.renew` with the old and new expiry. The update is `... WHERE id = $1 AND kind = 'token' AND revoked_at IS NULL`, so a revoke that wins the race is reported, not overwritten.
- The token's use count is not reset (TD-116). Agents already registered are unaffected, since they authenticate with their own secret.

**One overlay layer**

- `lib/place.js` (pure) computes `{top, left, width, maxHeight, side}` from the anchor, the panel and the viewport: below if it fits, else above if there is more room, else clamped; left clamped inside the margins. `useDismiss` in `hooks.js` closes on a pointer-down outside the panel and the trigger, on focus leaving, and on Escape (stopped, so a dialog around it stays open). `ui/Popover.jsx` renders `popover="manual"` in the top layer, places itself through CSSOM writes, and repositions on resize, scroll and size change.
- `OverflowMenu` and the listbox of `Select` and `MultiSelect` move onto `Popover`. The select list is as wide as its field. `popover="manual"` is used because `auto` light-dismisses on pointer-down and the trigger's click then reopens the panel, which is the select's toggle defect today. The shell's `follow()` already closes `:popover-open` before navigating.
- `Dialog` is the only modal. `SideSheet` and its `side` branch are removed and its 59 references renamed. A `size` prop (`sm` 440, `md` 560, `lg` 720 px) replaces the two layouts. Dialogs centre; below 640 px a form is full screen and a confirmation stays a card. The focus trap, the busy lock, focus return and reduced motion are kept.
- Anchor positioning stays rejected (ADR 0024): the CSSOM placement works inside the CSP on the supported browsers.

**Seed data**

- `ci-server seed-demo --i-understand-this-is-demo-data`, in `cli/seeddemo.go` over a non-test package `internal/server/demoseed`. It writes through the store, backdates run history, and needs no agent and no git host: projects `Demo-Shop` and `Demo-Platform`, pools and agents in every state, tokens in every state (one expiring tomorrow), robots, users and a custom role, connections under the reserved `.invalid` domain, pipelines in folders (including empty folder records), runs in queued, running, waiting for approval, succeeded, failed and canceled with plans made by the real compiler, approvals, environments with checks and deployments, variable groups, secure-file placeholders, a few log lines per job and audit rows written through `store.Audit`, so the chain still verifies.
- It refuses, before writing, unless all hold: the long flag is given; an enabled global Admin exists; the database has no run, pipeline or project outside the demo projects (a `Demo-` project whose `project.create` audit row carries `demo: true`; a `Demo-` project a user made does not count); and `CI_PUBLIC_URL`, when set, names a loopback host. `serve` never imports it (a test checks). It is idempotent by natural key and has no reset, since audit rows cannot be deleted. Demo names carry the `Demo-`, `demo-` and `demo.` prefixes.
- Running and waiting runs depend on a live-looking agent; the demo server starts with `CI_HEARTBEAT_TIMEOUT=720h`. A test runs one scheduler and watchdog pass over a seeded database and asserts every seeded state is unchanged.

**Smaller decisions (settled in the design)**

- Pools and Agents are two routes, `/agents` and `/pools`, with one tab strip of links; one sidebar item is current on both.
- The Tasks screen, its nav item and its route are removed; `/tasks` redirects to `/guide`. The server route and the catalogue entries stay.
- The sidebar's first category is Projects (the caller's projects as links, plus "All projects"); the top select goes, and the page header shows the project name. Labelled categories are disclosures; the sidebar collapses to an icon rail on wide screens. Both are stored in one `localStorage` key through a wrapper that never throws.

**Shortcuts**

- TD-112: two seed paths, the e2e harness and `seed-demo`.
- TD-113: folders cannot be renamed, moved, or deleted while they hold pipelines.
- TD-114: canonical names are a convention across text columns, not a key.
- TD-115: role name uniqueness is checked in the handler only.
- TD-116: renewing a token keeps its use count.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Fold every name to lowercase on input | Low | No migration and no edge code, but a user who types `Platform` sees `platform`. Kept as the fallback for one name type if an exact-match site cannot be canonicalised. |
| Case-insensitive collation or the `citext` extension | Medium | An extension is a new database dependency; a collation on the column changes every comparison at once, including ones that should stay exact. |
| Make every SQL site compare with `lower()` | High | About 20 sites plus two text copies, and each new query must remember to. One edge keeps the rest exact. |
| Rename and rewrite stored copies when a name changes | High | Needs name changes, which nobody asked for. |
| Folders stay a string on the pipeline; "New folder" holds the path in the browser until a pipeline uses it | Low | An empty folder disappears on reload, which is what the user complained about. |
| One `folders.manage` permission | Low | Cannot give create without delete, and the Own rule differs: create follows `pipelines.create` (All) and delete follows `pipelines.move` (Own). |
| Folder records keyed by id with a parent id | Medium | Needed only for rename and move (TD-113); a path with a unique index does the job now. |
| Renew by adding days to the old expiry | Low | Two rules next to create's "within 365 days from now", and an expired token would gain days from a date in the past. |
| Renew by issuing a new value and revoking the old one | Medium | Does not keep the same value, which is the point of the request. |
| Renew with no permission, only `regtokens.create` | Low | Create is All-only because a token takes over agent names; renewal extends an existing token and should follow revoke. |
| Automatic renewal before expiry | Medium | Needs a policy and a job; nobody asked for it. Notification is TD-11. |
| Native `popover="auto"` for every menu | Low | Light dismiss on pointer-down plus the trigger's click reopens the panel. |
| CSS anchor positioning | Low | Rejected in ADR 0024 for the browser floor, and it would not clamp. |
| A floating-element library | Medium | A new dependency outside ADR 0024's list for about 40 lines of geometry. |
| Keep the side sheet and fix only the select | Low | The user asked for centred popups, and two layouts keep two code paths. |
| Seed through the HTTP API with a script | Medium | The API cannot create runs in every state without real agents and a reachable git host. |
| Seed in a migration or in `serve` | Low | It would run in production. |
| Grow the e2e harness into the seeder | High | It needs real agents and a fake git host in a test binary; deferred (TD-112). |
| Remove `tasks.view` and `tasks.import` with the screen | Low | `GET /api/tasks` and roles that reference them still exist; removal is a separate breaking change. |

## Consequences

**Positive**

- Users type names as they write them, and URLs work in any case. Migration 0012 cannot fail on existing data.
- Menus, selects and dialogs share one rule for closing and one placement function with unit tests, and a select can no longer be clipped by a dialog.
- A folder can exist before its first pipeline, and one function keeps its spelling the same everywhere.
- An expired token is renewed in one click and the agent hosts keep the same value.
- Every screen can be shown filled on a development database, and the guards make the command unusable against real work.
- The sidebar remembers how the user left it, and the Projects category answers "where am I" without a separate select.

**Negative**

- The edge canonicaliser is a convention. A new query that compares a user-typed name with `=` and skips the edge breaks mixed-case names; the all-routes upper-case test and a code-review rule are the guard.
- Three more catalogue permissions, four routes and a migration to document, and three drift tests that fail until `docs/rbac.md` has their rows.
- Run history in `seed-demo` is inserted by SQL, so it can drift from the real lifecycle when a table changes. The scheduler-pass test and the list-route test fail first.
- Demo agents look alive only while the server runs with a long `CI_HEARTBEAT_TIMEOUT`.
- Collapse and rail state is per browser, not per account.
- The migration cannot be undone by an older server, as with 0011.

## Revisit when

- A name must be renamable: the stored text copies (TD-114) need a rewrite, and so do their indexes.
- A SQL site is found that cannot sit behind the edge: fold that name type to lowercase.
- A project count passes about 50: the Projects category needs search or recent projects.
- Folders need rename or move, or a folder that holds pipelines must be deleted: add a parent id and a move route (TD-113).
- Token expiry needs a reminder or an automatic renewal: build it with the approval notifications (TD-11).
- Demos need running agents, or the run lifecycle changes enough that inserted rows drift: unify the harness and the seeder (TD-112).
- A popover needs more than anchoring, such as virtual lists or nested menus: take a headless library, as ADR 0024 allows.
