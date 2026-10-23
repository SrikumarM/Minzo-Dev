---
title: M14c web UI rewrite on Vite and Tailwind CSS - Plan
type: feat
date: 2026-10-23
topic: web-ui-vite-tailwind-rewrite
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# M14c web UI rewrite on Vite and Tailwind CSS - Plan

> Note: the design follows the user's reference prototype, and ADR 0024 records it. The typefaces are Archivo (text) and JetBrains Mono (code), as built.

## Goal Capsule

- **Objective:** After M14c, people who use the web UI work in a dense, modern product UI with its own identity: pipelines, runs, the stage graph, approvals and environments read the way current pipeline tools present them. Every M14 and M14b screen, permission rule and behaviour works exactly as before, and `ci-server` still ships one self-contained binary under the same Content-Security-Policy.
- **Means:** rebuild `web/` on Vite and Tailwind CSS v4 with a small, licence-checked dependency set (KD1 to KD8), following a design plan written before any markup (R20).
- **Product authority:** the user's directive of 2026-10-23, verbatim: "use react + vite + tailwind + ..etc change the UI only entirly" and "use /frontend-design skills as well". The user rejected the M14b UI as "old form filling" and shared screenshots of a commercial pipeline product as the reference look. The coordinator relayed seven numbered requirements and the constraints below. The run is headless: no question went to the user, and every open choice is decided here and recorded under Key Decisions.
- **Authority hierarchy:** the Requirements (R-IDs) win on behaviour and toolchain. docs/web-ui.md sections 1 to 18 and 20 win on screen behaviour wherever this plan is silent. The Design plan section wins on look.
- **Open blockers:** none for planning. Implementation starts only after M15 is committed (Dependencies).
- **Stop conditions:** stop and report, without working around it, when a package the plan needs fails the licence lint outside the KD6 exceptions; when any change would need a CSP change or a Go change beyond the build, the embed and the licence lint; when neither the chosen typeface nor its fallback has working tabular figures; or when a flow can pass only by changing a documented behaviour.
- **Execution profile:** four waves of parallel units with disjoint files (U1 to U13), starting from the commit that lands M15. The tree is green after each wave, not after each unit.
- **Who finishes and ships:** `ce-work` executes the Planning Contract below. After U13's final gate passes, the work is committed and pushed to `origin main`, as the user directed.

---

## Product Contract

### Summary

Rebuild the SPA in `web/` on Vite and Tailwind CSS v4, with Lucide icons and one bundled typeface. The screens, routes, copy and API calls stay the same. The look comes from a new design plan that replaces docs/web-ui.md section 19, and the 47 browser flows (M14b's 44 plus M15's three) are ported to the new markup.

### Problem Frame

M14 shipped the SPA as plain JSX built by one esbuild call, with house CSS, house SVG icons and system fonts only (ADR 0021). M14b redesigned it inside the same limits: 22 screens, a 2,000-line stylesheet and a humanist system font stack (docs/web-ui.md section 19).

The user looked at the result and called it "old form filling". Two causes show in the record. The font stack names faces most machines lack, so Windows renders Calibri, an office-document face, and the pinned Playwright image renders a different Linux face, so the screenshots never showed what users see. The screens are also built as stacked panels and long forms. The user's reference look is a dense ops tool: a pipelines list with Recent, All and Runs tabs, a pipeline page with Runs, Stages and Branches tabs, a run page whose stages are connected cards with a "Waiting for review" side panel, and environment pages with Deployments and Approvals and checks tabs. M14b already built those behaviours. It did not build that look.

ADR 0021 ruled out Vite, component libraries and font files to keep the dependency set small and the licence rule simple. The user has now asked for the modern stack by name, so this plan re-decides those exclusions one by one.

### Key Decisions

- KD1. **Vite and Tailwind CSS v4 replace esbuild and the house stylesheet.** This is the user's directive. It gets its one challenge here: ADR 0021 rejected Vite as a bundler and plugin chain that one esbuild call did not need. The challenge does not hold now. Tailwind v4's first-party build integration is its Vite plugin, and Vite also replaces `web/build.mjs` and its HTML templating. The cost is a larger build-only dependency tree, including lightningcss under MPL-2.0, which KD6 handles. Governs R5, R13, R19.
- KD2. **Icons come from lucide-react (ISC), at a 1.5 stroke.** The new layout needs about 40 consistent 16px icons (nav, folder tree, branch, commit, copy, back, more, search, close). A maintained, tree-shaken set costs a few kilobytes, and drawing them in house is design work the project should not spend. Lucide is also the icon set of the generic shadcn look, so the plan uses it differently (the review below). The status lamps, the product mark and the stage-graph track stay house-drawn, because they are the product's own elements. Governs R6, R24.
- KD3. **No accessible-primitive library; the house primitives stay on native `<dialog>` and the Popover API.** Radix is ruled out by the CSP: its modal scroll lock injects a `<style>` element, which `style-src 'self'` refuses, and a nonce is impossible on an embedded, ETag-cached `index.html`. The flows fail on that console error. Headless UI and React Aria pass the CSP, but they would replace about 350 lines of dialog, select, menu and tab code that the browser flows already prove. The gain would be keyboard edge cases no flow has shown missing. Headless UI is the upgrade path when a primitive the platform lacks is needed, such as a virtualised combobox or a date picker. Governs R7.
- KD4. **No router or data-fetching library.** The house router and the `usePoll` hook are under 200 lines with tests, and they implement the documented refresh rules exactly: the next poll only after the previous answer, a pause on a hidden tab, one refresh on return. TanStack Query would add a cross-screen cache nobody asked for and refetch semantics that would all need re-verifying. The same holds for wouter or React Router against the house router. Governs R7.
- KD5. **Two bundled typefaces, both under OFL-1.1: Archivo for text and JetBrains Mono for code.** A bundled face renders the same on every OS and in the screenshots, which a system stack cannot. JetBrains Mono separates I, l and 1, and 0 and O, which matters in build numbers, SHAs, token prefixes and agent names; Archivo is the reference prototype's face and has weight and width axes. OFL-1.1 allows bundling with software when the copyright line and the licence text travel with the font and the font is not sold on its own. It is accepted for fonts only. Logs, SHAs and code use JetBrains Mono, so two faces ship. Governs R10, R12, R22, R23.
- KD6. **The licence lint splits shipped packages from build-only ones.** Shipped code is what users receive, so the four-licence rule stays for it, with one exception for font packages (KD5). Build-only packages run inside the pinned Node image and leave nothing in `web/dist`. MPL-2.0 is copyleft per file and binds only distribution of those files, so lightningcss and its platform packages may carry it as named build-only exceptions. `tslib` (0BSD, no conditions), bundled inside Tailwind's wasm32 platform package, is the third named build-only exception. Naming them, rather than allowing MPL-2.0 for any dev package, keeps every new exception a reviewed lint edit. Governs R10, R11, R12.
- KD7. **node:test stays; no Vitest.** The unit tests are pure-logic files in `src/lib` that already pass. Vitest would add a runner and a DOM emulator for component tests that the 47 browser flows already cover. Governs R32.
- KD8. **JSX compiles with Vite's built-in transform; no React plugin.** The plugin's value is Fast Refresh on a dev server, and builds run only in Docker, with no dev server. Its Babel chain also pulls caniuse-lite, which is CC-BY-4.0. Governs R8.
- KD9. **One JS chunk, no code splitting.** Lazy chunks would add one more kind of hashed-asset 404 during a rolling upgrade, which is TD-99. One chunk is a shortcut with a size trigger. Governs R15.
- KD10. **The signal-box identity stays; its execution is rebuilt.** The rejected look came from execution (the font fallback, form-like panels, loose density), not from the lamps and the track. Those are the product's own elements, and the stage graph is where the reference look and the identity meet. Governs R20, R26.
- KD11. **New tech-debt ids start at TD-110, as the coordinator directed.** The working tree shows M15 using ids up to TD-102, so TD-103 to TD-109 stay free for M15's late additions. Governs R38.

### Requirements

**Scope and carry-over**

- R1. Every M14 and M14b screen, route, flow and behaviour carries over unchanged: docs/web-ui.md sections 1 to 15 and 20, and R3, R4, R6 to R13, R23, R33 to R39, R48 to R54, R59 to R75 and R81 to R92 of the M14b plan (docs/plans/2026-10-23-1459-feat-ui-redesign-rbac-robots-audit-plan.md). That set includes RBAC-driven navigation, Own scope, Tokens and Robots, the roles editor, the audit chain indicator, the Guide, run history, approvals on the run page, the environment pages, live SSE logs, and polling that stops on a hidden tab.
- R2. The server API and every Go behaviour stay as they are. Go changes are limited to what the build and embed need (R13 to R19) and to the licence lint (R10, R11).
- R3. Copy keeps its words. Every heading, label, button text, accessible name, toast, empty state and error sentence in docs/web-ui.md stays, in sentence case. Where the design plan changes a word, docs/web-ui.md and the flows change in the same commit.
- R4. This plan supersedes M14b's R1 (design plan text), R2 (system fonts only) and R5 (house icons; react and react-dom only). M14b's R4 (tokens defined once, with light and dark sets chosen by `prefers-color-scheme`), R8 (the quality floor) and R9 (screenshots) stand, and R21, R27 to R31 and R35 refine them.

**Stack**

- R5. The SPA builds with Vite and is styled with Tailwind CSS v4 through `@tailwindcss/vite`. Source stays JavaScript with JSX, with no TypeScript, on the current `react` and `react-dom`.
- R6. Two runtime dependencies are added: `lucide-react` (ISC) and the two font packages `@fontsource-variable/archivo` and `@fontsource-variable/jetbrains-mono` (OFL-1.1). The dev dependencies become `vite`, `tailwindcss`, `@tailwindcss/vite` and `@playwright/test`. The direct `esbuild` dependency goes.
- R7. No component, primitive, router, data-fetching, state, class-merging or CSS-in-JS library is added (KD3, KD4). Dialogs, side sheets, menus, selects, tabs and toasts stay house components on the native `<dialog>` element and the Popover API. Routing stays the house router, and refresh stays the house `usePoll` hook.
- R8. JSX compiles with Vite's built-in transform, and no React plugin is installed (KD8).

**Licences and NOTICE**

- R9. Every exact version is pinned in `web/package.json`, and `web/package-lock.json` is regenerated only through `scripts/web.sh lock`.
- R10. A shipped package (no `"dev": true` in the lockfile) must carry MIT, ISC, Apache-2.0, BSD-2-Clause or BSD-3-Clause. Packages under `@fontsource-variable/` may carry OFL-1.1 instead.
- R11. A build-only package follows the same rule, with three named exceptions while they are build-only: `lightningcss` and its `lightningcss-*` platform packages may carry MPL-2.0, and `tslib` may carry 0BSD. If any of them becomes a shipped package, the lint fails.
- R12. `NOTICE` names every shipped npm package with its licence, as today. It also carries the typeface's copyright line and the full OFL-1.1 text. The allowed-licence line in docs/architecture.md states both exceptions.

**Build, embed and CSP**

- R13. `scripts/web.sh build` runs the `node:test` self-checks, then `vite build` into `web/dist`: `index.html`, plus hashed files under `dist/assets` that `web/embed.go` serves as immutable, unchanged.
- R14. `web/dist/.gitkeep` stays committed and survives every build. A checkout that never built still compiles and serves the placeholder page.
- R15. The bundle is one JS entry chunk and one stylesheet plus the font files, with no dynamic import (KD9, TD-110).
- R16. The built `index.html` has no inline script, no inline style and no `style` attribute. Vite's modulepreload polyfill is off. No asset is inlined as a `data:` URI, so fonts and images load from `/assets` under `font-src 'self'` and `img-src 'self'`. The CSP string in `web/embed.go` does not change.
- R17. Source sets no `style` prop. Geometry, such as the stage-graph track, is drawn with SVG attributes or utility classes.
- R18. Every install, build and browser test runs only through `scripts/web.sh`, in pinned Docker images and never on host Node. The Node tag stays `node:24.21.0-trixie-slim` unless the pinned Vite's `engines` need a newer one; then `scripts/web.sh` and `deploy/server.Dockerfile` move together. `deploy/server.Dockerfile` still builds the bundle with `npm ci --ignore-scripts` and `npm run build`.
- R19. `web/build.mjs` is deleted. The Vite config and the Tailwind stylesheet carry the SPDX header, and the lint walk still skips `web/dist`.

**Visual design**

- R20. Before any markup, docs/web-ui.md section 19 is replaced by the Design plan below, and the build follows it. Any deviation found while building is written back to section 19 in the same change.
- R21. Colour, type, spacing and radius are CSS variables declared once in the Tailwind theme. A dark value set replaces the light one under `prefers-color-scheme: dark`, so components use token utilities and need no `dark:` variants.
- R22. Text is set in Archivo, latin, latin-ext and vietnamese subsets, as a variable face, loaded from `/assets` with `font-display: swap`. Logs, SHAs, token prefixes and diagnostic paths use JetBrains Mono (TD-111).
- R23. Every figure in a table, a duration, a count or a timer uses tabular figures. If the face's `tnum` feature does not equalise digit widths, the face is replaced before any screen is built (KD5).
- R24. Icons are `lucide-react` at 16px with a 1.5 stroke, muted at rest and in ink when active. Only navigation items, search fields and icon-only buttons carry an icon, and every icon-only button has an accessible name.
- R25. The shell, the lists, the run page and the side sheets follow the layout and the wireframes of the Design plan.
- R26. The run page's stage graph is the one memorable element. Stage cards stand in `dependsOn` columns joined by a drawn track, as the Design plan shows, and they keep the behaviour of M14b R71, R72 and R86.

**Quality floor**

- R27. Both themes meet WCAG 2.2 AA, as measured in the Design plan's contrast table: text 4.5:1; icons, control edges and focus rings 3:1.
- R28. Every screen works at 360px wide with no horizontal page scroll. Below 640px, touch targets are 44px tall, and a wide table scrolls inside its own frame.
- R29. Every control shows a visible focus ring: 2px in Enamel with a 2px offset. Side sheets and dialogs keep focus inside, close on Escape and return focus to their opener.
- R30. Nothing moves on its own. Under `prefers-reduced-motion: reduce`, every transition and animation is off.
- R31. Every status shows a lamp shape and its word, so colour is never the only signal.

**Tests**

- R32. The `src/lib` self-checks stay on `node:test` and run before every build.
- R33. All 47 Playwright flows pass against the new markup. They keep reading the page by role, label and text. The four class reads in use today (`.chain`, `.log-mark`, `toHaveClass(/log-error/)` and `.guide-status`) move to roles, labels or `data-` attributes, because utility classes are not a contract.
- R34. Each flow still fails on a console error, a page error or a visible Retry panel, so a CSP refusal fails the run.
- R35. Every screen has screenshots at 1280px and 360px in the light and the dark theme, through the existing `shot` helper in `web/e2e/setup.mjs`.

**Docs and tech debt**

- R36. A new ADR, numbered after M15's ADR 0023, supersedes the toolchain decisions of ADR 0021 (esbuild, no libraries, system fonts, house icons) and records KD1 to KD9. ADR 0021's status line points to it.
- R37. Docs that describe the toolchain change with it: docs/web-ui.md section 19 (R20), the `scripts/web.sh` header, the docs/architecture.md licence line (R12) and `NOTICE`.
- R38. Each shortcut carries a `shortcut: <limit>, <when to upgrade> (TD-nn)` comment and a docs/tech-debt.md row, from TD-110 onward (KD11). The plan knows of two: TD-110, one JS chunk until the entry chunk passes 300 KB gzipped or TD-99 is fixed; and TD-111, latin and latin-ext font subsets only until users need another script.
- R39. No third-party CI product name appears in code, UI copy, docs, comments or commit messages outside `docs/migration/` and `internal/server/gitprovider/kinds.go`, and the brand lint stays green.

---

### Design plan

This section becomes docs/web-ui.md section 19 (R20). It follows the frontend-design process (a token plan, then a review against the generic defaults), and the app-screen rules of the taste skill.

#### Brief

- **Audience:** CI/CD engineers who queue runs and read failures; release approvers who decide what reaches production, often from a phone; platform admins who manage roles, tokens and robots.
- **Primary job:** see what failed, what waits for your decision and what is deployed where, then act in one or two clicks.
- **Setting:** opened many times a day on office monitors, and on phones in daylight or a dark room, on networks that may have no internet access. Nothing loads from another origin.
- **Reference:** a dense ops tool with icon-and-label navigation, underlined tabs, two-line list rows led by a status icon, and a run page whose stages are cards joined by lines. The plan takes that density and that structure. The identity is its own.

#### Idea

The product stays a signal box (KD10). The sidebar is the lever frame: one plate per screen, with an icon and a name. Every list is the train register: ruled rows, each led by its lamp, so the lamps form one column down the left edge like a panel of indicators. The run page is the line diagram on the wall: stations on a drawn track, lit where the run has been, dashed where it has not reached, stopped at a red lamp where it failed. The product mark is a short stretch of that track, a hollow station, a line and a lit lamp.

What changes from M14b is the execution. A bundled, hyperlegible face replaces the font fallback. Two-line rows and a 14px body set the density. Underlined tabs replace stacked panels. Side sheets with a fixed footer replace long forms.

#### Colour

Four named colours carry the frame, and three signal colours carry status. Every other tone is a step of one of them.

| Name | Token | Light | Dark | Role |
|---|---|---|---|---|
| Ballast | `--ground` | `#EEF0EC` | `#0E100F` | Sidebar and window ground: a cool grey with a trace of green, a near-black with the same trace. Never navy, slate or cream. |
| Paper | `--surface` | `#FFFFFF` | `#171A18` | The working sheet, tables, stage cards, side sheets, menus, inputs. |
| Graphite | `--ink` | `#161B22` | `#E9EBEE` | Text, the reached track, the active icon, the primary button fill. |
| Enamel | `--accent` | `#1A56C4` | `#80A8FF` | The running lamp and the running stretch of track, links on name cells, the selected tab's underline, the focus ring. Nothing else. |
| Signal red | `--red` | `#B42318` | `#FF7D6E` | Failed, rejected, offline, errors. Never decoration. |
| Signal amber | `--amber` | `#8A5100` | `#EBAE4E` | Waiting for review, a lock or a start; succeeded with issues; the approvals count. |
| Signal green | `--green` | `#17703F` | `#5FC98B` | Succeeded, idle agents, approved, active tokens. |

Derived steps: `--muted` text `#565E68` / `#A1A8B0`; `--raised` (the active nav pill, row hover) `#E2E5E0` / `#262A27`; `--line` (sheet and card edges) `#D9DCD6` / `#2C302D`; `--rule` (row rules, one step lighter than `--line`); `--edge` (input and secondary-button borders) `#788089` / `#767D86`; and a tint per signal for chips and the review banner: red `#FCEBE9` / `#3A1D19`, amber `#FBF0DC` / `#33270F`, green `#E4F2E9` / `#15301F`, Enamel `#E7EEFB` / `#1A2741`.

Contrast, measured with the WCAG formula. Each cell gives the ratio on Paper / Ballast / raised:

| Foreground | Light | Dark |
|---|---|---|
| Graphite | 17.3 / 15.1 / 13.6 | 14.7 / 16.0 / 12.2 |
| Muted | 6.6 / 5.7 / 5.2 | 7.3 / 8.0 / 6.1 |
| Enamel (links, focus ring) | 6.6 / 5.8 / 5.2 | 7.5 / 8.2 / 6.2 |
| Signal red | 6.6 / 5.7 / 5.2 | 7.0 / 7.6 / 5.8 |
| Signal amber | 6.4 / 5.6 / 5.1 | 8.9 / 9.7 / 7.4 |
| Signal green | 6.1 / 5.3 / 4.8 | 8.5 / 9.3 / 7.1 |
| Control edge | 4.0 / 3.5 / 3.1 | 4.2 / 4.6 / 3.5 |
| Each signal on its own tint | red 5.7, amber 5.7, green 5.3, Enamel 5.7 | red 6.1, amber 7.4, green 6.9, Enamel 6.4 |
| Primary label (Paper on Graphite) | 17.3 | 14.7 |

Lamps are the M14b set, unchanged in shape: a filled disc with a check for Succeeded, a ring with a check for Succeeded with issues, a filled disc with a cross for Failed, a ring with its right half filled for Running (now in Enamel), a dashed ring for Queued, a disc with two bars for Pending approval, a ring with two bars for the other waits, a ring with a dash for Skipped, and a ring with a slash for Canceled.

#### Type

| Role | Face | Size / line height | Weight | Use |
|---|---|---|---|---|
| Title | Archivo | 20 / 28 (18 / 24 below 640px) | 600 | The one h1 per screen |
| Section | Archivo | 16 / 24 | 600 | Sheet, panel and stage-card titles; the product name |
| Body | Archivo | 14 / 20 | 400, and 600 for object names | Cells, navigation, fields, buttons |
| Small | Archivo | 12 / 16 | 400, and 600 for chips | Table headers, group labels, meta lines, hints, chips. Nothing is smaller. |
| Log | JetBrains Mono | 13 / 20 | 400 | Log lines, SHAs, token prefixes, diagnostic paths |

Five sizes, two weights. Figures are tabular wherever they align or update (R23). Headings stand alone with no label above them. Copy is sentence case everywhere, and the capitals in the sketches below show layout only.

#### Layout

One left edge per screen: the h1, the tabs, the toolbar, the row text and the track all start 24px inside the sheet (16px below 640px). Text is left-aligned, and numeric columns are right-aligned. Only the sign-in column and the text of an empty state are centred. Spacing runs on a 4px base, with one 16px gap between blocks. Rows are 40px for one line and 56px for two. Controls are 32px tall (44px below 640px), and navigation rows are 32px on a 34px pitch. Radii step down: 8px for the sheet, 6px for cards and controls, 4px for chips.

**Shell.** A 240px sidebar on Ballast holds, from the top: the mark and name, the project switcher (a searchable select), then the menus of M14b R10, each item a 16px icon and a label, under 12px sentence-case group labels in Muted. The active item is a neutral raised pill. The Dashboard item carries the only count, in amber. Guide, My account and the user row with Sign out sit at the bottom. The sheet is Paper, inset 8px from the window's top, right and bottom, with a 1px `--line` edge and no shadow. There is no top bar on a desktop. Below 900px the sidebar folds behind a Menu button in a 48px top bar, and it opens as a full-height sheet over a scrim.

```text
desktop 1280: shell and Pipelines, Recent tab
+-----------------------+----------------------------------------------------------------------------+
| o--* pipelines        | Pipelines                                                  [New pipeline]  |
| [ web             v ] |                                                                            |
|                       |  Recent   All   Runs                                                       |
| [d] Dashboard       2 |  ======--------------------------------------------------------------------|
|                       |  [s Filter pipelines                ]                         12 pipelines |
| Delivery              |                                                                            |
| [p] Pipelines         |  (v) web-app           20261023.4 • Fix the login redirect      2 min ago  |
| [e] Environments      |      web/frontend      Manual, Lee Tan, main                    4 min 11 s |
|                       |  (x) orders-api        20261023.2 • Bump the pg driver          1 h ago    |
| Agents                |      services          Push, main                               1 min 3 s  |
| [a] Pools and agents  |  (=) deploy-config     20261022.9 • Rotate the certificates     1 day ago  |
| [t] Tokens            |      No folder         Schedule, main                           12 s       |
| [r] Robots            |                                                                            |
|                       |                                                                            |
| Project settings      |                                                                            |
| [c] Connections       |                                                                            |
| [l] Library           |                                                                            |
|                       |                                                                            |
| [g] Guide             |                                                                            |
| [u] My account        |                                                                            |
| (L) Lee Tan  Sign out |                                                                            |
+-----------------------+----------------------------------------------------------------------------+
```

```text
phone 360: Pipelines                        phone 360: Menu open
+----------------------------------+        +-----------------------------+------+
| [=] o--* pipelines               |        | o--* pipelines          [x] |scrim |
+----------------------------------+        | [ web                 v ]   |      |
| Pipelines         [New pipeline] |        | [d] Dashboard             2 |      |
|  Recent   All   Runs             |        | Delivery                    |      |
|  ======------------------------- |        | [p] Pipelines               |      |
| [s Filter pipelines            ] |        | [e] Environments            |      |
| (v) web-app            2 min ago |        | ...                         |      |
|     20261023.4 • Fix the login   |        | (L) Lee Tan        Sign out |      |
|     Manual, main      4 min 11 s |        +-----------------------------+------+
+----------------------------------+
```

**Lists.** Every list sits directly on the sheet under its tabs and toolbar, never inside a card. A row is led by its lamp. The object's name is in 600 ink, and the name is the row's link. A Muted second line carries its context. Time and duration are right-aligned in tabular figures. A row has at most one visible text action and an overflow menu named "More actions for `<object>`". Table headers are 12px Muted sentence case with no band, and rows are separated by `--rule` lines, never zebra stripes. The All tab's folder tree indents 16px per level with a chevron button per folder.

**Run page: the track.** The review banner, if any, sits above the header. The header holds a back button, the run title as the h1, then one Muted line of facts as separate phrases: the status word, the pipeline link, the reason and requester, the branch with its short SHA, and the elapsed time. Actions sit at the right. Under the Summary and Jobs tabs, stage cards 232px wide stand in `dependsOn` columns, 48px apart. A track runs between them: solid Graphite into a stage that was reached, Enamel into the running stage, dashed Muted into a stage not reached, and ending at a stage that failed. The track has no arrowheads: it reads left to right, like a line diagram. Each card shows its lamp and name, then the M14b R71 facts, one per line. A waiting card shows the amber "Waiting" chip and "n check(s) in progress". The Jobs toggle expands a card in place. Below 640px the columns stack and the track runs top to bottom down the left edge.

```text
desktop 1280: run page with an approval waiting
+------------------------------------------------------------------------------------------------+
| (=) 1 approval needs your review before this run can continue to production.         [Review]  |
+------------------------------------------------------------------------------------------------+
| [<] 20261020.3 • Fix the login redirect                       [Cancel]  [Redeploy]  [Run new]  |
|     Pending approval   dotnet-iis-app   Manual by lee.tan   main 3f2a9c1   6 min 2 s           |
|                                                                                                |
|  Summary   Jobs                                                                                |
|  =======---------------------------------------------------------------------------------------|
|                                                                                                |
|  +------------------------+        +------------------------+        +------------------------+ |
|  | (v) Build              |        | (v) Deploy_staging     |        | (=) Deploy_production  | |
|  | 3 of 3 jobs completed  |========| 1 of 1 jobs completed  |========| [Waiting]              | |
|  | 2 min 4 s              |        | 41 s                   |        | 1 check in progress    | |
|  | 1 artifact             |        | 1 of 1 approved        |        | 0 of 2 approved        | |
|  | [v Jobs]               |        | [v Jobs]               |        | [v Jobs]               | |
|  +------------------------+        +------------------------+        +------------------------+ |
|                                                                                                |
|  Errors, repositories, parameters, artifacts and git status follow as Summary sections.        |
+------------------------------------------------------------------------------------------------+
```

**Side sheets.** Every create and edit form, the queue dialog and the review panel open as a 480px sheet from the right, on Paper, with a `--line` edge and a shadow (with menus and dialogs, the only things that float). The title row holds a Close icon button. The body scrolls, and the footer with the primary action and Cancel stays fixed. Below 640px the sheet is full screen. Short confirmations stay centred dialogs that name their object. The review panel groups pending approvals by environment, with each group's decision controls inside the group, and lists the decided approvals below them.

```text
desktop 1280: Waiting for review
+-----------------------------------------------------+------------------------------------------+
| run page, inert under a scrim                       | Waiting for review                   [x] |
|                                                     |------------------------------------------|
|                                                     | Approval                                 |
|                                                     | production                               |
|                                                     | (=) Waiting for approval        0 of 2   |
|                                                     | Stage Deploy_production, expires in 6 d  |
|                                                     |                                          |
|                                                     | Instructions                             |
|                                                     | Check the staging smoke tests first.     |
|                                                     |                                          |
|                                                     | Comment                                  |
|                                                     | [                                      ] |
|                                                     | Optional to approve, needed to reject.   |
|                                                     | The audit log keeps it.                  |
|                                                     | [Approve]  [Reject]                      |
|                                                     |------------------------------------------|
|                                                     | Decided                                  |
|                                                     | (v) staging, approved by ana.ruiz, 2 h   |
+-----------------------------------------------------+------------------------------------------+
```

**Dashboard and environments.** The Dashboard keeps one sheet divided by rules into regions, read in the order of the primary job, with no KPI tiles. Each environment page has the Deployments, Approvals and checks, and Resources tabs, as two-line lists in the list style above. The "Check execution order" table keeps its columns.

#### Principles

1. **The lamp is the status.** Every row has one status mark, a lamp with its word. Red appears only where something failed, once per object.
2. **Quiet frame, loud facts.** The sidebar, rules and headers stay Ballast, line and Muted. Ink and colour go to names, build numbers, errors and the decisions that wait.
3. **The track is the run.** It is the one drawn element, and nothing else on any screen competes with it.
4. **Dense, not cramped.** A 14px body, 56px two-line rows and one gutter. Density comes from structure, not from shrinking type.
5. **Find, then act.** Every list opens with a filter. Every row has one obvious action, and the rest wait in its overflow menu. An existing object is always picked from the API's list, never typed.
6. **One primary action per view, filled in Graphite.** Secondary actions are outlined. A destructive action is outlined in Signal red and confirmed by name. Button text names the action, with no arrow.
7. **Motion answers a person.** A sheet slides 16px and fades in 160 ms, and a menu fades in 120 ms. Nothing else moves, and reduced motion turns both off.

#### Review against the generic defaults

The first draft was checked against the frontend-design tells and the taste skill's tells of generated dashboards, by asking what the same brief would produce for any admin tool, and against the risk of copying the reference.

| Default | Used? | Decision |
|---|---|---|
| The shadcn default look: Inter, zinc greys, one radius on everything, Lucide at a 2px stroke, an icon on every button | Partly, revised | The draft used Lucide at its default stroke with icons on primary buttons, and a zinc dark theme (`#09090B` / `#18181B`). Now: a 1.5 stroke, icons only where R24 allows them, the hyperlegible face, radii that step down (8, 6, 4), and dark grounds with Ballast's green trace. |
| Copying the reference: a blue primary fill, blue selection everywhere, arrowheads on the stage graph | Yes in the draft, revised | Enamel was the primary fill in the draft. It is now limited to the running state, links on name cells, the selected tab and focus; the primary is Graphite. The stage graph is a track without arrowheads. |
| SaaS card kit: identical rounded cards, a soft shadow on each, gradient washes | No | Lists sit on the sheet, and the Dashboard divides regions by rules. Stage cards are cards because each one is an object, and they have an edge but no shadow. No gradients anywhere. |
| Cream ground with a terracotta accent | No | Ballast is a cool grey, and the only hues are Enamel and the three signals. |
| Acid green or vermilion on near-black | No | The dark theme has no accent of its own: the same four hues, lifted for contrast. |
| All-caps eyebrows above headings | No | Group labels are 12px sentence case, and headings stand alone. |
| Meta strings joined with middle dots | No, with one kept rule | Meta lines are separate phrases. The "•" in "20261023.4 • Fix the login redirect" stays, because it is the run's documented title (docs/web-ui.md "Run titles", M14b R66), the same string the flows and git hosts read. |
| "→" appended to buttons and links | No | Buttons name their action. The back button is an icon-only control named "Back to pipelines". |
| Monospace for small data labels | No | Monospace only for logs, SHAs, token prefixes and paths. Build numbers and counts use the text face with tabular figures. |
| A top bar with search, a bell and an avatar | No | No top bar on a desktop. Search belongs to each list's toolbar. |
| KPI tiles with icons in tinted circles, or a sparkline | No | The Dashboard answers with the items themselves. Pass rate and average duration on the Analytics tab are plain figures with the run count each covers. |

Cut in the review: a coloured left border on failing rows (the red lamp already marks them), an animated pulse on running lamps (motion nobody asked for), a breadcrumb trail above every h1 (item pages have a back button and the sidebar shows the place), and a theme switch (the system setting decides, and a switch would be a second value in browser storage beside `ci.lastProject`).

---

### Key Flows

- F1. Build and embed
  - **Trigger:** a developer runs `make web` or `scripts/web.sh build`, or `deploy/server.Dockerfile` builds its web stage.
  - **Steps:** `web/` streams into the pinned Node image; `npm ci --ignore-scripts`; the `node:test` self-checks; `vite build` writes `dist/index.html` and hashed assets; only `dist/` streams back; `go build` embeds it.
  - **Outcome:** the server serves the new SPA under the unchanged CSP, and `web/dist/.gitkeep` is still in place.
  - **Covered by:** R13 to R19.
- F2. Add or update an npm package
  - **Trigger:** a change to `web/package.json`.
  - **Steps:** `scripts/web.sh lock` regenerates the lockfile; `make test` runs the licence lint; a shipped package needs its `NOTICE` line.
  - **Outcome:** the lint passes only within R10 and R11, and NOTICE lists every shipped package.
  - **Covered by:** R9 to R12.
- F3. Port a flow
  - **Trigger:** a screen's markup is rebuilt.
  - **Steps:** keep the screen's accessible names and copy; replace any class locator with a role, label or `data-` attribute; run `scripts/web.sh e2e flows/<file>`; take the screen's screenshots.
  - **Outcome:** the flow passes with no console error, and four screenshots exist for the screen.
  - **Covered by:** R3, R33 to R35.

Screen behaviour flows are unchanged and stay as M14b plan F-IDs and docs/web-ui.md describe them.

### Acceptance Examples

- AE1. **Covers R11.** Given `lightningcss` with licence MPL-2.0 and `"dev": true` in the lockfile, when the lint runs, then it passes. Given the same package without `"dev": true`, then the lint names it with its licence.
- AE2. **Covers R10, R12.** Given `@fontsource-variable/archivo` under OFL-1.1, shipped and named in NOTICE, then the lint passes. Given an OFL-1.1 package outside `@fontsource-variable/`, then the lint fails.
- AE3. **Covers R16.** Given a fresh `web/dist`, then `index.html` contains no `<script>` without `src`, no `<style>` element and no `style=` attribute, and no built file references a `data:` URI. Given any screen in a flow, then no CSP refusal reaches the console.
- AE4. **Covers R14.** Given a clean checkout, when `scripts/web.sh build` finishes, then `git status` shows no change to `web/dist/.gitkeep`. Given a checkout that never built, then `go build` succeeds and `/` serves the placeholder.
- AE5. **Covers R23.** Given the bundled face with `font-variant-numeric: tabular-nums`, when "1111" and "8888" render at 14px, then both have the same width. If they do not, the face is replaced before any screen is built.
- AE6. **Covers R1.** Given the run page open on a running run, when the tab is hidden for 20 s, then no poll is sent during that time; when the tab is shown again, then exactly one refresh is sent, and the 5 s cycle resumes.
- AE7. **Covers R28.** Given the Pipelines Recent tab at 360px, then each row shows the lamp, the name and the time on line 1 and the run title on line 2, and the page's scroll width is not more than 360px.
- AE8. **Covers R30.** Given `prefers-reduced-motion: reduce`, when a side sheet opens, then it is in its final position in the first frame.

### Success Criteria

- A person who used the M14b UI does the same jobs on the same routes with the same words, and the screenshots read as a current product: the same faces on every OS, dense two-line lists, underlined tabs and a stage graph that reads at a glance.
- The 47 flows, `make test` (licence and brand lints included) and the unit self-checks pass, with no CSP refusal in any flow.
- Every screen has four screenshots (1280 and 360px, light and dark) from the pinned Playwright image.
- `ce-plan` can write the Planning Contract without choosing a dependency, a colour, a typeface or a layout.

### Scope Boundaries

- No API, route or Go behaviour change beyond R2.
- No new screen, action or field. Artifact download (TD-80), pipeline edit (TD-79), stage rerun and a Review button on the waiting stage card stay out.
- No TypeScript, dev server, hot reload, Storybook, visual-regression diffing, internationalisation, theme switch or service worker.
- No component library (shadcn/ui, Radix, Headless UI, React Aria, MUI), no TanStack Query, and no router library (KD3, KD4).
- No change to how the server caches, versions or serves assets across replicas (TD-99 stays open).

### Dependencies / Assumptions

- M15 is committed before implementation starts. M15 touches docs/tech-debt.md, ADR numbering (0023), docs/architecture.md, scripts/dev.sh and the test harness, so M14c's doc and lint edits rebase on it.
- Checked against the registry on 2026-10-23: Vite 8.3.5 needs Node `^20.19.0 || >=22.12.0`, so `node:24.21.0-trixie-slim` stays.
- Checked against the registry on 2026-10-23: apart from lightningcss, its platform packages and `tslib`, everything Vite, Tailwind and Lucide pull in carries an allowed licence. The lint, not this plan, stays the gate.
- Assumption, checked by AE5: Archivo is published as `@fontsource-variable/archivo` with working tabular figures. If either fails, the face is replaced.
- The flows read the page mostly through roles and labels today: 362 `getByRole`, 48 `getByLabel`, 29 `getByText` and 14 `locator` calls. So a port that keeps the accessible names changes few lines.

### Outstanding Questions

**Resolve Before Planning:** none.

**Deferred to Planning:** none open. The six planning questions are settled in the Planning Contract: the Vite pin and JSX setting (KTD1), source detection (KTD1), the lint's exceptions and fixtures (KTD2, U2), the locator replacements (KTD1, U8, U11, U12), the TD ids (KTD8) and where class strings live (KTD4).

### Sources / Research

- docs/web-ui.md: sections 1 to 18 and 20 (behaviour), section 19 (the M14b design plan this replaces).
- docs/adr/0021-web-ui-spa-embed-and-live-logs.md: the toolchain, CSP, licence and system-font decisions superseded here, and the rejected-options table (Vite, libraries, embedded font).
- docs/adr/0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md: the M14c mechanism record (versions read from the registry on 2026-10-23, Vite config, tokens, typeface packaging, lint rule, locator moves, migration), which the Planning Contract binds (KTD1).
- docs/adr/0022-roles-own-scope-robots-audit-chain-and-guide.md and docs/plans/2026-10-23-1459-feat-ui-redesign-rbac-robots-audit-plan.md: R1 to R92, the behaviours that carry over.
- `web/embed.go`: the CSP string, `all:dist` embed, immutable `/assets/` and no-cache `index.html`.
- `scripts/web.sh` and `deploy/server.Dockerfile`: the pinned `node:24.21.0-trixie-slim` image, tar streaming without `node_modules`, `npm ci --ignore-scripts && npm run build`.
- `internal/lint/npm_license_test.go`: the four-licence rule for every lockfile package and the NOTICE rule for non-dev packages, which R10 and R11 extend.
- `web/e2e/setup.mjs`: the console, page-error and Retry checks, and `shot` at 1280x800 and 360x740 in both themes.
- docs/tech-debt.md: TD-99 (hashed assets across replicas), TD-79, TD-80; M15's plan uses TD-99 to TD-102.
- The frontend-design skill (the token plan and the generic-default tells) and the taste skill's app-screen rules (shell archetypes, tables, status pills, type sizes and the dashboard tells), applied in the Design plan.

---

## Planning Contract

**Product Contract preservation:** changed: R11 adds `tslib` (0BSD) as the third named build-only exception, which the coordinator directed and ADR 0024 records; R33 counts 47 flows and four class reads (M15 adds three flows, and `toHaveClass(/log-error/)` was missed). The Summary, KD3, KD6, KD7, Success Criteria, Dependencies and Outstanding Questions follow those two changes. No other scope change.

### Key Technical Decisions

- KTD1. **ADR 0024 owns the mechanism; this plan records only its deltas.** The Vite config, the build script and `web/dist.test.mjs`, `source(".")`, the tokens under `@theme inline`, the typeface packaging, the lint rule's shape, the four locator moves and the overflow menu's CSSOM placement are as ADR 0024 "Decision" states. Exact pins in `web/package.json`: `react` and `react-dom` 19.3.0, `lucide-react` 1.61.0, `@fontsource-variable/archivo` and `@fontsource-variable/jetbrains-mono` 5.3.0, `vite` 8.3.5, `tailwindcss` and `@tailwindcss/vite` 4.3.3, and `@playwright/test` 1.63.0, unchanged so the Playwright image tag stays. One owner keeps the ADR and the plan from drifting apart.
- KTD2. **`tslib` (0BSD) is the third entry in the lint's named build-only list**, as the coordinator directed and ADR 0024 records. npm writes `@tailwindcss/oxide-wasm32-wasi`, which bundles `tslib`, into every lockfile, and npm `overrides` cannot drop an optional dependency. At the first `scripts/web.sh lock`, check that bundled entries (`"inBundle": true`) carry `license` and `"dev": true`. If one has an empty licence, the lint fails closed and the Goal Capsule stop condition applies.
- KTD3. **The smoke flow builds its parts page with Vite's JavaScript `build` API instead of esbuild.** `web/e2e/flows/smoke.spec.js` imports `build` from `esbuild` today. Vite 8 lists esbuild only as an optional peer, so the import breaks once the direct dependency goes. The flow builds `web/e2e/parts.jsx` in memory (`write: false`) through the project's `web/vite.config.js`, and `parts.jsx` imports `../src/app.css`, so the parts page gets the same Tailwind output as the SPA. Rejected: keeping esbuild as a dev dependency for one test, which keeps two bundlers and leaves the parts CSS outside Tailwind.
- KTD4. **Class strings live once.** Native controls take their look from the components layer in `web/src/app.css`, keyed by the class names the screens already write: `primary`, `danger`, `icon` and `text`. `text` stays a modifier because 24 call sites use it and it is the row's one visible text action in the Design plan. Every other part's classes live in the `web/src/ui/` component that owns it. Screens carry layout utilities only, with no `@apply` outside `app.css` and no class-merging helper.
- KTD5. **The house sheets retire through a `legacy` cascade layer, and each edit to them has one owner.**
  1. U1 imports `style.css` and the five screen sheets into `@layer legacy`, ordered `theme, base, legacy, components, utilities`, and the screens drop their own sheet imports.
  2. U4 deletes from `style.css` every token name that `app.css` now defines (`--ground`, `--ink`, `--line`, `--radius-control`, `--font-mono`, `--scrim` and more), and the element-level rules that the base and components layers now own: reset, `html`, `body`, headings, links, focus, buttons, fields, `table`, `th`, `td` and `main > h1`. Legacy-only names (`--control`, `--inset`, `--radius`, `--shadow`, `--font-text`) stay in `style.css`, because class rules still on screen read them until wave 3. `color-scheme` and the checkbox `accent-color` move into the new root and base layer rather than being dropped.
  3. Wave 3 never edits a sheet. The remaining legacy rules are class-scoped, so they go dead as the markup drops those classes.
  4. U13 deletes all six sheets and the layer.
- KTD6. **Waves run in parallel units that own disjoint files, and the gate runs per wave.** The Unit Index names each file's owner. A unit that needs a file another unit owns reports the need instead of editing it. docs/web-ui.md belongs to U3 in wave 1 and to U13 in wave 4: deviations found in waves 2 and 3 are reported, and U13 writes them to section 19 before the single commit (R20). After each wave, the build, `make test` and all 47 flows must pass. A failure goes back to the unit that owns the file.
- KTD7. **AE5 is a permanent assertion in the smoke flow.** It renders "1111" and "8888" in the bundled face, with tabular figures at 14px, after the face has loaded, and compares their widths. It stays, so a font package upgrade that loses `tnum` fails the run (ADR 0024 "Revisit when").
- KTD8. **The shortcuts are TD-110 and TD-111 (R38); the committed register ends at TD-102 after M15.** The TD-110 comment sits on the `build` block of `web/vite.config.js`, and the TD-111 comment sits on the font import in `web/src/app.css`, each in the `shortcut: <limit>, <when to upgrade> (TD-nn)` form.
- KTD9. **Token values the Design plan leaves open:** `--rule` is `#E6E8E3` light and `#232724` dark (decorative rules, so no contrast floor); the floating shadow is `0 8px 24px` at 12% Graphite light and 50% black dark; the scrim is dark Ballast (`#0E100F`) at 40% light and black at 60% dark; the breakpoints are `sm` at 640px and `shell` at 900px. U3 records them in section 19.
- KTD10. **The look is checked per screen group, then across screens.** Each wave-3 unit runs the frontend-design and taste-skill app-screen look-and-fix loop on its own screenshots in `bin/web-e2e/shots/`, against section 19. U13 runs the cross-screen pass once the legacy layer is gone. The two screens without screenshots today, Login and NotFound, get theirs in U6, inside the existing login flow, so the count stays 47.

### High-Level Technical Design

The waves and the units in each. An arrow means the target needs the source merged first.

```mermaid
flowchart TB
  M15[M15 commit] --> W1
  subgraph W1[Wave 1: toolchain]
    U1[U1 Vite, lockfile, legacy layer]
    U2[U2 licence lint, NOTICE, toolchain docs]
    U3[U3 web-ui.md section 19]
  end
  W1 --> W2
  subgraph W2[Wave 2: foundations]
    U4[U4 tokens, base, native controls]
    U5[U5 ui primitives]
    U6[U6 shell, Login, NotFound]
  end
  W2 --> W3
  subgraph W3[Wave 3: screen groups]
    U7[U7 Pipelines, Pipeline, Queue, Dashboard]
    U8[U8 Run, stage graph, logs]
    U9[U9 Environments and settings]
    U10[U10 Agents, Tokens, Robots]
    U11[U11 Admin and Account]
    U12[U12 Guide and Tasks]
  end
  W3 --> U13[Wave 4: U13 retire house sheets, close out]
  U13 --> P[commit and push to origin main]
```

The build after U1 (F1). Only the first and last steps touch the host.

```mermaid
flowchart TB
  A[web/ streamed into node:24.21.0-trixie-slim, without node_modules and dist] --> B[npm ci --ignore-scripts]
  B --> C[node --test src/lib self-checks]
  C --> D[vite build: index.html, one JS chunk, one stylesheet, two woff2 files]
  D --> E[node --test dist.test.mjs: no inline script or style, one chunk, no data: URI]
  E --> F[dist/ streamed back beside the committed .gitkeep]
  F --> G[go:embed all:dist in ci-server, CSP unchanged]
```

### Assumptions

These are unconfirmed bets, made without a user to confirm them.

- M15's final commit changes no web file beyond `web/src/logstream.jsx` and `web/e2e/flows/logs.spec.js`. If it changes more, the units still start from that commit, and the owner of each file absorbs the change.
- The look in waves 1 and 2 need not match the final design. Wave-3 units judge their own screens (KTD10), and U13 judges the result across screens.
- Tailwind generates a utility for any house class name that is also a utility name (such as `hidden`, `table`, `border` or `grid`), so wave 1 may shift the look slightly. The wave-1 gate judges behaviour and breakage, not pixel equality with M14b.
- No copy changes, so no flow text changes beyond the four class reads (R3).
- Waves may be checkpointed locally. The single push to `origin main` happens after U13.

### Implementation Constraints

- JavaScript runs only through `scripts/web.sh`, in the pinned Node and Playwright images, never on host Node (R18). Go runs only through `MSYS_NO_PATHCONV=1 scripts/dev.sh`.
- Any edit script uses Python only as `python -I`, with bytes I/O and LF line endings.
- `web/embed.go` and its CSP do not change, and `web/dist/.gitkeep` stays committed (R14, R16).
- No third-party CI product name outside `docs/migration/` and `internal/server/gitprovider/kinds.go` (R39).
- Every shortcut carries the KTD8 comment form and a docs/tech-debt.md row.

### System-Wide Impact

- The server image build (`deploy/server.Dockerfile`, unchanged) and the Playwright run install about eighty more lockfile entries, most of them platform binaries. M15's `test/e2e/run.sh` builds that image, so it exercises the new build too.
- The licence lint changes for every future npm package: a new non-allowed licence needs a named entry (KTD2).
- No API, route, Go behaviour, serving or caching change (R2).

### Risks

| Risk | Handling |
|---|---|
| A bundled lockfile entry lacks `license` or `dev` | Checked at the first lock; the lint fails closed (KTD2) |
| Archivo's `tnum` does not equalise digits | AE5 in wave 1; U1 swaps the package, U2 renames the font lines in `NOTICE` and the lint fixture before the wave-1 gate, and U13 records it in section 19 |
| Vite 8 and Rolldown 1.x are young majors | Exact pins; `dist.test.mjs` checks the output shape on every build |
| A Vite default switches JSX to the classic runtime | The runtime is set explicitly (ADR 0024) |
| Legacy rules override utilities mid-migration | KTD5 removes the element rules in wave 2; class rules die with their classes |
| Two parallel units need the same file | Unit Index ownership; the need is reported, and the wave gate assigns it (KTD6) |
| A dependency writes a `style` attribute or a `<style>` element | R34 fails the flow on the CSP console error |
| Old tabs ask for a removed hashed file (TD-99) | One chunk (TD-110); serving unchanged |

---

## Implementation Units

| U-ID | Title | Files touched | Wave | Depends on |
|---|---|---|---|---|
| U1 | Vite toolchain with the house sheets in a legacy layer | `web/package*.json`, `web/vite.config.js`, `web/index.html`, `web/dist.test.mjs`, `web/build.mjs`, `web/src/main.jsx`, `web/src/app.css`, sheet imports in 19 screens, `web/e2e/parts.jsx`, `smoke.spec.js`, `scripts/web.sh` | 1 | M15 commit |
| U2 | Licence lint, NOTICE and toolchain docs | `internal/lint/npm_license_test.go`, `NOTICE`, `docs/architecture.md`, ADR 0021, `README.md`, `docs/tech-debt.md` | 1 | M15 commit |
| U3 | Design plan into docs/web-ui.md section 19 | `docs/web-ui.md` | 1 | M15 commit |
| U4 | Tokens, base layer and native controls | `web/src/app.css`, `web/src/style.css` | 2 | U1 |
| U5 | House primitives on tokens and Lucide | `web/src/ui/*.jsx`, `smoke.spec.js` | 2 | U1 |
| U6 | Shell, sign-in and not-found | `web/src/app.jsx`, `Login.jsx`, `NotFound.jsx`, `login.spec.js` | 2 | U1 |
| U7 | Pipelines, pipeline page, queue dialog, Dashboard | `Pipelines.jsx`, `Pipeline.jsx`, `QueueDialog.jsx`, `Dashboard.jsx`, `pipelines.spec.js`, `deployed.spec.js` | 3 | U4, U5, U6 |
| U8 | Run page, stage graph, review sheet, log viewer | `Run.jsx`, `run/*.jsx`, `logstream.jsx`, `failing`, `logs`, `redeploy`, `retry` and `approvals` specs | 3 | U4, U5, U6 |
| U9 | Environments, checks editor, connections, library | `Environments.jsx`, `Environment.jsx`, `ChecksEditor.jsx`, `Connections.jsx`, `Library.jsx`, `environments.spec.js`, `settings.spec.js` | 3 | U4, U5, U6 |
| U10 | Pools and agents, tokens, robots | `Agents.jsx`, `Tokens.jsx`, `Robots.jsx`, `agents.spec.js` | 3 | U4, U5, U6 |
| U11 | Users, roles, projects, audit log, My account | `Users.jsx`, `Roles.jsx`, `Projects.jsx`, `Audit.jsx`, `Account.jsx`, `admin.spec.js` | 3 | U4, U5, U6 |
| U12 | Guide and tasks | `Guide.jsx`, `Tasks.jsx`, `guide.spec.js` | 3 | U4, U5, U6 |
| U13 | Retire the house sheets and close out | the six sheets, `web/src/app.css`, `docs/web-ui.md`, `docs/roadmap.md`, cross-screen fixes | 4 | U1 to U12 |

Screen files sit under `web/src/screens/` and flow files under `web/e2e/flows/`. In wave 1, U1 owns only the sheet-import line in each of the 19 screens that import a sheet; in wave 3 the screen units own those files whole.

### U1. Vite toolchain with the house sheets in a legacy layer

- **Goal:** the SPA builds with Vite and Tailwind, and every screen still behaves as in M14b.
- **Requirements:** R5, R6, R8, R9, R13 to R19, R22, R23, R32, R34; F1; AE3, AE4, AE5.
- **Dependencies:** the M15 commit.
- **Files:** `web/package.json`, `web/package-lock.json`, `web/vite.config.js` (new), `web/index.html`, `web/dist.test.mjs` (new), `web/build.mjs` (deleted), `web/src/main.jsx`, `web/src/app.css` (new), the sheet-import line of `web/src/screens/{Account,Agents,Audit,ChecksEditor,Connections,Dashboard,Environment,Environments,Guide,Library,Pipeline,Pipelines,Projects,Robots,Roles,Run,Tasks,Tokens,Users}.jsx`, `web/e2e/parts.jsx`, `web/e2e/flows/smoke.spec.js`, `scripts/web.sh` (header comment only).
- **Approach:**
  1. Pin the packages (KTD1), set the build script as ADR 0024 states, and regenerate the lockfile with `scripts/web.sh lock`. Check the bundled entries (KTD2).
  2. Write `web/vite.config.js` as ADR 0024 states, with the TD-110 comment (KTD8).
  3. Make `web/index.html` the Vite entry: the SPDX comment, the root element and one module script for `/src/main.jsx`.
  4. Create `web/src/app.css` with the layer order and the house sheets under `legacy` (KTD5), the Tailwind import with `source(".")`, and the font import with the TD-111 comment. Tokens wait for U4.
  5. Point `main.jsx` at `./app.css`, and remove the sheet import from the 19 screens.
  6. Write `web/dist.test.mjs` as ADR 0024 states.
  7. Move the parts page to Vite's build API (KTD3), and add the AE5 assertion (KTD7).
  8. Reword the `scripts/web.sh` header for Vite and the built-output check.
- **Execution note:** this unit is packaging; prove it with a build, the built-output check and the full flow run before any styling work starts.
- **Patterns to follow:** `web/build.mjs` (the output contract it replaces), `web/e2e/setup.mjs` (the console and Retry checks), the SPDX header on every new file.
- **Test scenarios:**
  - Covers AE3. A fresh build passes `dist.test.mjs`: `index.html` has no `<script>` without `src`, no `<style>` element and no `style=` attribute; `dist/assets` holds one `.js`, one `.css` and two `.woff2` files; no stylesheet holds `url(data:`.
  - Covers AE3. Each failing branch of `dist.test.mjs` is checked once by hand against a doctored copy of `dist`: an inline script, a second `.js` file and a `data:` URI each fail with the offending file named. No fixture is kept.
  - Covers AE4. After `scripts/web.sh build` on a clean checkout, `git status` shows `web/dist/.gitkeep` unchanged.
  - Covers AE5. In the smoke flow, "1111" and "8888" have equal widths in the bundled face with tabular figures at 14px.
  - The parts-page test in the smoke flow passes on the Vite-built bundle, with the same overflow menu, side sheet and multi-select keyboard steps.
  - All 47 flows pass with no CSP refusal on the console (R34).
- **Verification:** with U2 merged, the build, `make test` and all 47 flows pass, and the built `index.html` references one hashed script and one hashed stylesheet under `/assets`.

### U2. Licence lint, NOTICE and toolchain docs

- **Goal:** the lint accepts exactly the new shipped and build-only sets, and the docs describe the new toolchain.
- **Requirements:** R10, R11, R12, R36, R37, R38; F2; AE1, AE2.
- **Dependencies:** the M15 commit.
- **Files:** `internal/lint/npm_license_test.go`, `NOTICE`, `docs/architecture.md` (the licence constraint and the ADR index row for 0024), `docs/adr/0021-web-ui-spa-embed-and-live-logs.md` (status line only), `README.md` (the `web/` line), `docs/tech-debt.md` (rows TD-110 and TD-111, and an M14c line in the milestone table).
- **Approach:**
  1. Extend `npmLicenseProblems` with the font-scope rule and a named build-only list (KTD2, ADR 0024 "Licence lint"). The failure message stays the existing one.
  2. Add `lucide-react (ISC)` and `@fontsource-variable/archivo (OFL-1.1)` and `@fontsource-variable/jetbrains-mono (OFL-1.1)` to `NOTICE`, with each typeface's copyright line and the full OFL-1.1 text from the package's `LICENSE`.
  3. State the shipped rule and both exceptions in the docs/architecture.md licence line (R12). Add the ADR 0024 row, and point ADR 0021's status line at ADR 0024 (R36).
  4. Write the two TD rows and the milestone line (KTD8).
- **Patterns to follow:** the existing `TestNPMLicenseProblems` cases and `writeNPMFixture`; the row format in docs/tech-debt.md.
- **Test scenarios:** cases in `TestNPMLicenseProblems`. The fixture NOTICE names the font package, `lightningcss` and `tslib`, so each case tests the licence rule alone.
  - Covers AE1. `node_modules/lightningcss`, MPL-2.0, dev: no problem.
  - `node_modules/lightningcss-linux-x64-gnu`, MPL-2.0, dev: no problem.
  - Covers AE1. `node_modules/lightningcss`, MPL-2.0, not dev: one licence problem naming the package and `MPL-2.0`.
  - `node_modules/other`, MPL-2.0, dev: a licence problem.
  - Covers AE2. `node_modules/@fontsource-variable/archivo`, OFL-1.1, not dev: no problem.
  - Covers AE2. `node_modules/somefont`, OFL-1.1: a licence problem.
  - `node_modules/@fontsource-variable/x`, MPL-2.0: a licence problem.
  - `node_modules/a/node_modules/tslib`, 0BSD, dev: no problem.
  - `node_modules/tslib`, 0BSD, not dev: a licence problem.
- **Verification:** the lint package passes on the M14b lockfile alone and, after the wave merge, on U1's lockfile.

### U3. Design plan into docs/web-ui.md section 19

- **Goal:** section 19 states the M14c look before any markup changes (R20).
- **Requirements:** R20, R21, R25, R37.
- **Dependencies:** the M15 commit.
- **Files:** `docs/web-ui.md` (section 19 only).
- **Approach:** replace section 19 with the Design plan above, in the doc's own voice, plus the KTD9 values. The implementation pointer names `web/src/app.css` for the tokens and the `web/src/ui/` components for the parts, in place of `style.css`. Sections 1 to 18 and 20 do not change.
- **Test expectation:** none -- documentation; the brand lint covers its words.
- **Verification:** section 19 matches the Design plan's tokens, type, layout and principles, and carries the KTD9 values.

### U4. Tokens, base layer and native controls

- **Goal:** the section 19 tokens drive every screen, and native controls take the new look.
- **Requirements:** R21, R23, R27, R29, R30.
- **Dependencies:** U1.
- **Files:** `web/src/app.css`, `web/src/style.css`.
- **Approach:**
  1. Declare the tokens once in the theme layer, with the dark set under `prefers-color-scheme: dark`, and map them with `@theme inline` after clearing Tailwind's palette, fonts, sizes, radii, shadows and breakpoints (ADR 0024 "Styling and tokens", KTD9). Point `--font-sans` at the bundled face. The root sets `color-scheme: light dark`, so native controls, scrollbars and select popups follow the theme.
  2. Write the base layer and the components layer (KTD4), including the 44px controls below `sm` and `accent-color: var(--ink)` for checkboxes and radios.
  3. Delete the `style.css` token names and element rules that `app.css` now owns, and keep the legacy-only names (KTD5).
- **Patterns to follow:** the hex values in the Design plan's colour table, copied exactly, so the contrast table stays true.
- **Test expectation:** none -- styling; the wave-2 flows and screenshots prove it, and AE8 sits with U5.
- **Verification:** no `dark:` variant and no default-palette colour name appears in `web/src`, every token hex matches section 19, and the dark screenshots show dark native controls and scrollbars.

### U5. House primitives on tokens and Lucide

- **Goal:** every shared part takes the section 19 look, with its props, ARIA and keyboard behaviour unchanged.
- **Requirements:** R7, R17, R24, R26, R28, R29, R30, R31; AE8.
- **Dependencies:** U1.
- **Files:** `web/src/ui/*.jsx`, `web/e2e/flows/smoke.spec.js` (AE8 assertion only).
- **Approach:**
  1. Map `Glyph` names to Lucide components at 16px with a 1.5 stroke and `aria-hidden`. The `mark` stays house-drawn (KD2), and the call sites do not change.
  2. Status lamps in `Icon.jsx` keep their shapes. The running fill moves to Enamel, and colours come from fill and stroke token utilities (R31). Each lamp `<svg>` carries `data-lamp` with its lamp name, because the stage graph locates lamps by it once the `lamp` class goes (U8).
  3. `Dialog` and `SideSheet` stay on `<dialog>`. The sheet is 480px from the right, full screen below `sm`, with a scrolling body and a fixed footer. It slides 16px and fades in 160 ms.
  4. `OverflowMenu` keeps its Popover API and CSSOM placement. `Select` keeps its listbox in flow. `Tabs` underline the pressed button.
  5. `Table` renders two-line rows with `--rule` separators and right-aligned numbers, in a frame that scrolls itself below `sm`. `Time` and durations use tabular figures.
  6. The remaining parts (Chip, PageHeader, Toolbar, Empty, Field, Panel, Copy, RunRef, Diagnostics, DeployedGrid, Confirm, Toast, Status) take utilities only. `aria-busy` stays on loading panels.
- **Patterns to follow:** each part's current header comment and props contract.
- **Test scenarios:**
  - The parts-page test passes unchanged: the overflow menu's arrows, wrap and Escape; the side sheet's focus trap and focus return; the multi-select's Backspace chip removal.
  - Covers AE8. With reduced motion emulated, the parts page's side sheet has no running animation or transition on its first frame after opening.
  - Every icon-only button the flows reach is found by its accessible name.
- **Verification:** the wave-2 gate passes, and no `style=` attribute appears in the rendered DOM of the parts page.

### U6. Shell, sign-in and not-found

- **Goal:** the sidebar, the top bar below 900px, Login and NotFound follow section 19's shell.
- **Requirements:** R1, R3, R25, R28, R35.
- **Dependencies:** U1.
- **Files:** `web/src/app.jsx`, `web/src/screens/Login.jsx`, `web/src/screens/NotFound.jsx`, `web/e2e/flows/login.spec.js`.
- **Approach:** build the shell to section 19 "Shell" on the `shell` breakpoint, keeping docs/web-ui.md section 1's behaviour: menus by permission, the project switcher, the amber Dashboard count with its accessible name, and the folded sidebar's Escape, close, outside click and inertness. Login keeps its centred column. `PasswordForm` stays in `Account.jsx`, which U11 owns. Add the `login` and `not-found` screenshots inside the existing login flow (KTD10).
- **Patterns to follow:** the current `app.jsx` layout and the `lib/nav.js` grouping.
- **Test scenarios:**
  - The smoke flows for navigation by permission, the Dashboard count and the folded sidebar pass unchanged.
  - The login flow passes and takes the `login` and `not-found` screenshots at both widths in both themes.
- **Verification:** at 360px the shell has no horizontal page scroll, and the sidebar opens from the Menu button.

### U7. Pipelines, pipeline page, queue dialog and Dashboard

- **Goal:** the list screens take the reference look: two-line rows led by lamps, underlined tabs, the queue form in a side sheet, and a Dashboard divided by rules.
- **Requirements:** R1, R3, R25, R28, R31; AE7.
- **Dependencies:** U4, U5, U6.
- **Files:** `web/src/screens/{Pipelines,Pipeline,QueueDialog,Dashboard}.jsx`, `web/e2e/flows/pipelines.spec.js`, `web/e2e/flows/deployed.spec.js`.
- **Approach:** apply section 19 "Lists" to the Recent, All and Runs tabs and the folder tree, and "Dashboard and environments" to the Dashboard, with no KPI tiles. `FolderPicker`, `RunHistory`, `pipelinesOf` and `QueueDialog` keep their exports, which `Pipeline.jsx` and `Run.jsx` import.
- **Test scenarios:**
  - Covers AE7. In the pipelines flow at 360px, a Recent row shows the lamp, the name and the time on line 1 and the run title on line 2, and the page's scroll width is no more than 360px.
  - The pipelines and deployed flows pass unchanged otherwise.
- **Verification:** the screenshots for these screens pass the look-and-fix loop (KTD10).

### U8. Run page, stage graph, review sheet and log viewer

- **Goal:** the run page is the track of section 19, and the log viewer exposes its state through attributes, not classes.
- **Requirements:** R1, R3, R17, R26, R28, R31, R33.
- **Dependencies:** U4, U5, U6.
- **Files:** `web/src/screens/Run.jsx`, `web/src/screens/run/{Jobs,Review,StageGraph,Summary}.jsx`, `web/src/logstream.jsx`, `web/e2e/flows/{failing,logs,redeploy,retry,approvals}.spec.js`.
- **Approach:**
  1. Build the header, the review banner, the Summary and Jobs tabs and the Review sheet to section 19 "Run page" and "Side sheets".
  2. In `StageGraph.jsx`, draw the track with SVG attributes and token stroke utilities, with no markers (R26). Columns come from `stageColumns`, and the `data-stage` hooks and the redraw on expand stay. Lamps are found by `[data-lamp]` (U5), not by class. Each edge takes its style in `StageGraph.jsx` alone, with `web/src/lib/` unchanged: Enamel into a stage whose status is running, solid Graphite into any other stage `track()` marks reached (waiting included), and dashed Muted into a stage not reached. Stages after a failed one are not reached, so the solid track ends at the failed stage and docs/web-ui.md section 6's dashed rule still holds.
  3. In `logstream.jsx`, the opened line gets `aria-current="true"`, and every line carries `data-kind` with its kind. `data-line` stays.
  4. Move the two class reads in `failing.spec.js` (ADR 0024 "Browser flows").
- **Test scenarios:**
  - The failing flow finds the opened error line by `aria-current="true"` and `data-kind="error"`.
  - On the `run-halted` run, the edge into the failed stage is solid and every edge out of it is dashed.
  - The logs, redeploy, retry and approvals flows pass unchanged.
- **Verification:** the `run`, `run-live`, `run-halted`, `run-review` and `run-waiting-approval` screenshots show the track solid into reached stages, Enamel into the running stage, dashed into unreached stages, and ending at a failed one.

### U9. Environments, checks editor, connections and library

- **Goal:** the environment and settings screens use two-line lists, underlined tabs and side-sheet forms.
- **Requirements:** R1, R3, R25, R28.
- **Dependencies:** U4, U5, U6.
- **Files:** `web/src/screens/{Environments,Environment,ChecksEditor,Connections,Library}.jsx`, `web/e2e/flows/environments.spec.js`, `web/e2e/flows/settings.spec.js`.
- **Approach:** the environment page keeps its Deployments, Approvals and checks, and Resources tabs, and the "Check execution order" table keeps its columns. In Connections, the secret part keeps "Set" and its Replace button as the only children of one element, because the settings flow reads that parent. `NAME_HINT` stays exported for `Agents.jsx`.
- **Test scenarios:** the environments and settings flows pass unchanged, including the secret part's parent text "SetReplace".
- **Verification:** the environment, connection and library screenshots pass the look-and-fix loop.

### U10. Pools and agents, tokens and robots

- **Goal:** the agent screens follow the list and side-sheet patterns.
- **Requirements:** R1, R3, R25, R28.
- **Dependencies:** U4, U5, U6.
- **Files:** `web/src/screens/{Agents,Tokens,Robots}.jsx`, `web/e2e/flows/agents.spec.js`.
- **Approach:** apply section 19 "Lists" and "Side sheets". Secrets shown once keep their copy and Copy control, and the helpers that `Tokens.jsx` exports for `Robots.jsx` keep their names.
- **Test scenarios:** the agents flows pass unchanged.
- **Verification:** the pools-and-agents, tokens and robots screenshots pass the look-and-fix loop.

### U11. Users, roles, projects, audit log and My account

- **Goal:** the admin screens follow the list and side-sheet patterns, and the flow reads the audit chain indicator by a test id.
- **Requirements:** R1, R3, R25, R28, R33.
- **Dependencies:** U4, U5, U6.
- **Files:** `web/src/screens/{Users,Roles,Projects,Audit,Account}.jsx`, `web/e2e/flows/admin.spec.js`.
- **Approach:** the chain indicator in `Audit.jsx` gets `data-testid="audit-chain"`, and the admin flow reads it with `getByTestId` (ADR 0024). `PasswordForm` in `Account.jsx` also serves Login, so it is restyled here.
- **Test scenarios:**
  - The admin flow finds the audit chain indicator by its test id, with the same text as before.
  - The other admin flows pass unchanged.
- **Verification:** the users, roles, role-editor, projects, audit and account screenshots pass the look-and-fix loop.

### U12. Guide and tasks

- **Goal:** the Guide and Tasks screens follow section 19, and the flow reads the task status by a test id.
- **Requirements:** R1, R3, R25, R28, R33.
- **Dependencies:** U4, U5, U6.
- **Files:** `web/src/screens/Guide.jsx`, `web/src/screens/Tasks.jsx`, `web/e2e/flows/guide.spec.js`.
- **Approach:** the status paragraph in `Guide.jsx` gets `data-testid="task-status"`, and the two guide reads use `getByTestId` (ADR 0024).
- **Test scenarios:**
  - The guide flow reads the task status by its test id, with the same text in both places.
  - The other guide flows pass unchanged.
- **Verification:** the guide, guide-page and tasks screenshots pass the look-and-fix loop.

### U13. Retire the house sheets and close out

- **Goal:** only Tailwind and the tokens style the SPA, the docs match what shipped, and the final gate passes.
- **Requirements:** R20, R27, R35, R37, R39; Success Criteria.
- **Dependencies:** U1 to U12.
- **Files:** `web/src/style.css` and `web/src/screens/{admin,agents,delivery,guide,settings}.css` (deleted), `web/src/app.css` (the legacy layer and its imports removed), `docs/web-ui.md` (section 19 deviations), `docs/roadmap.md` (an M14c entry, as M14b has), and any `web/src` file a cross-screen fix needs.
- **Approach:**
  1. Delete the six sheets and the `legacy` layer.
  2. Run the cross-screen look-and-fix pass on every screenshot (KTD10).
  3. Write every reported deviation, including an AE5 fallback if one happened, into section 19 (KTD6).
  4. Add the M14c roadmap entry.
  5. Build the server image once from `deploy/server.Dockerfile`.
- **Test scenarios:**
  - All 47 flows pass, and every screen has four screenshots.
  - No file outside docs/plans, ADR 0021 and the M14 history in docs/roadmap.md names `style.css`, `build.mjs` or `esbuild` as current.
- **Verification:** the Verification Contract passes in full.

---

## Verification Contract

| Gate | Command or check | Proves | When |
|---|---|---|---|
| Web build | `scripts/web.sh build` | `node:test` self-checks, `vite build` and `dist.test.mjs` (R13 to R16, R32, AE3) | every unit and wave |
| Go tests and lints | `MSYS_NO_PATHCONV=1 scripts/dev.sh make test` | licence, brand and SPDX lints and the embed tests (R10 to R12, R19, R39, AE1, AE2) | U2, then every wave |
| One flow file | `scripts/web.sh e2e flows/<file>` | the unit's flows pass with no console error (R33, R34) | each unit |
| All flows | `scripts/web.sh e2e` | all 47 flows and the screenshots in `bin/web-e2e/shots/` (R33 to R35) | after each wave |
| Placeholder build | the embed tests, with no `web/dist` build | a checkout that never built still compiles and serves the placeholder (AE4) | U1, U13 |
| Server image | a build of `deploy/server.Dockerfile` | `npm ci --ignore-scripts` and `npm run build` succeed in the image (R18) | U13 |
| Polling | `web/src/hooks.js` and `web/src/lib/` have an empty diff | M14b's polling rules hold unchanged (AE6) | U13 |
| Look | frontend-design and taste-skill app-screen review of the screenshots | section 19, contrast and density (R20, R25, R27) | wave 3 per unit, U13 across screens |

---

## Definition of Done

- All 47 flows, `make test` and the web build pass at the final gate, with no CSP refusal in any flow.
- `web/build.mjs`, `style.css`, the five screen sheets, the `legacy` layer and the direct `esbuild` dependency are gone, and `web/embed.go` has an empty diff.
- Every screen has four screenshots, and section 19 matches what shipped.
- `NOTICE`, docs/architecture.md, ADR 0021's status line, README.md, docs/tech-debt.md (TD-110, TD-111) and docs/roadmap.md describe the new toolchain.
- No dead-end or experimental code from abandoned attempts remains in the diff.
- The work is committed and pushed to `origin main` after the final gate.
