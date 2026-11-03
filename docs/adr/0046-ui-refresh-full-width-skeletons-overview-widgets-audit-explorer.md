# ADR 0046: Full-width screens, skeleton loading, Overview widgets and an Audit explorer

> Status: Accepted 2026-11-02.

Four review notes on the web UI had one cause each. The Guide and other screens stopped at a fixed
width (the shell at 1380px, the Guide article at 960px, the wizard at 960px), so tables and code sat
in a column on a wide monitor. The run page showed a title and the word "Loading" until its first
poll answered, and a user with reduced motion saw only a pulsing lamp. The all-projects Dashboard
(`/overview`) was one table and two lists, with no figure that answers "how are we doing". The Audit
log could filter, but not search the event data, show a row's details as a list, or leave the page.

**Decision.**

1. *Width.* The shell's `main` has no maximum width; a screen fills the window beside the sidebar.
   Prose keeps a readable measure (`max-w-[72ch]` on paragraphs and list items, `64ch` on page
   descriptions); tables, code, panels, the wizard steps and the Guide article use the full width.
   A single-purpose form (sign in, change password) keeps the width of its fields.
2. *Loading.* One component, `ui/Skeleton.jsx`, draws grey blocks shaped like the content: `Skeleton`
   (a block), `ListSkeleton` (ruled rows), `TableSkeleton`, and `RunSkeleton` (header, tabs, stage
   cards, log area). `Panel` shows `ListSkeleton` in place of the text "Loading", so every screen
   that loads through `Panel` gets it; the run page, before its first poll, shows `RunSkeleton`. The
   shimmer is one CSS gradient sweep (`.skeleton` in `app.css`) built from the `tint` and `rule`
   tokens, so it follows the theme. The app's reduced-motion rules already set `animation: none` on
   every element when the system or Preferences asks for it, so the skeleton is then still. Every
   skeleton is a `role="status"` region with a screen-reader-only "Loading" (`Panel` keeps its `aria-busy`). The
   running lamp's ring keeps turning under reduced motion, replacing the pulse
   [ADR 0045](0045-user-preferences.md) chose: it is the only sign that a run is live, and users read
   the pulse as a blink rather than as loading.
3. *Overview.* The all-projects Dashboard gains a row of six stat tiles (runs today, success rate and
   median duration over 7 days, running or queued, agents online, reviews waiting), a 7-day
   success/failure bar chart and an agent pool health widget (both inline SVG or CSS, no chart
   dependency), above the existing project table, recent runs and reviews. All figures come from
   routes the screen already reads: `GET /api/runs?project=&limit=100` per project (was 5), the
   per-project pipeline list, `GET /api/pools` for a user who holds `pools.view`, and the decidable
   approvals. The folding is a pure function, `overviewStats` in `lib/dashboard.js`, with unit tests.
   *Limit:* the 7-day figures cover the newest 100 runs of each project; the chart says so when a
   project has more.
4. *Audit.* The screen keeps the server filters (actor, action, target type and id, from, to) and adds
   free-text search over the action, actor, target and the event's data; a time column with the
   relative time and the absolute time under it; a row that expands to the event's details as a
   field/value list with nested values as JSON, and the raw JSON beside it; Load more; and **Export
   CSV**, which reads every page of the current server filter and writes the rows the search keeps.
   No server change: the audit route already takes `actor`, `action`, `targetType`, `targetId`,
   `since`, `until`, `limit` and `cursor`.

**Design plan (frontend-design pass).** The product's look is a flat, ruled page: sections under a 2px
ink rule, no cards, Archivo wide headings, lamps for state. The refresh keeps that and spends its one
boxed element on the stat tiles, because a figure needs a frame to read as a unit.

- *Colour.* Existing tokens only: `paper` canvas, `panel` tile ground, `rule` edge, `ink` and `ink-2`
  text, `ok`, `bad`, `idle`, `live`, `wait` for data marks. Brand amber and navy stay in the mark and
  the sidebar; data marks never use them, so amber never reads as a warning.
- *Type.* Archivo for labels; tile values use the page-title scale (`text-display`, extra bold,
  tabular). Mono for event actions and ids.
- *Layout.* Overview: tiles in a 2/3/6 column grid (2 at 360px), then trend (wide) beside pool health,
  then the old content. Left aligned throughout. Skeletons repeat the real layout so the page does not
  jump when data arrives.
- *Review against the default.* A big number, a small label and a gradient accent is the stock KPI
  tile. The tile here has no gradient and no icon; its label is the text a user would say ("Runs
  today"), and a second line gives the comparison that matters (failed count, runs counted), which is
  the part a reader acts on. The trend uses the status colours and a text table alternative instead of
  a decorative sparkline.
- *Accessibility.* Every tile is a labelled group; the chart is `role="img"` with a text summary and
  each bar has a `<title>`; the Audit expander is a button with `aria-expanded`; targets are 44px
  below 640px; nothing scrolls the page sideways at 360px (tables scroll in their own frame).

**Alternatives.** A chart library: rejected, the repo takes no new dependency and two bar series are a
dozen SVG rects. A server `/api/overview` summary: rejected for now, the screen's reads already scale
with projects (TD-141); revisit with it. Server-side audit text search (`q`): rejected, it needs a
`data::text` scan with no index; the SPA searches the pages it holds, and Export CSV reads all pages
of the server filter for a full-history search in a spreadsheet. A different skeleton per screen:
rejected, the shapes that matter are list rows, table rows and the run page.

**Consequences.** Wide windows show more columns and longer lines in tables. Loading looks the same on
every `Panel` screen. The Overview makes up to 100 runs per project per 15 s poll rather than 5.
Export reads the whole filtered history, so a very long audit log makes a long download; the button
shows progress and a cap of 20,000 rows applies (`shortcut`, noted in the code).
