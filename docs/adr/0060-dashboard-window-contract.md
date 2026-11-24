<!-- SPDX-License-Identifier: Apache-2.0 -->
# ADR 0060: What a dashboard window covers

**Status:** Accepted
**Date:** 2026-11-23
**Supersedes:** nothing. Refines the response shape set by `GET /api/runs/stats` ([api/rest.md](../api/rest.md)).

## Context

`GET /api/runs/stats?days=7|30` answers with three things: `current`, the totals of the chosen
window; `previous`, the totals of the equal-length window before it; and `days`, **twice** the
window in day buckets, oldest first, so one array feeds both a sparkline and the comparison without
a second round trip.

Twice the window was a deliberate saving, but the answer does not say which half a reader is
looking at, and the first screen built on it got all three of the following wrong at once. On a
server holding 28 runs in the last 30 days and none at all in the 30 before, the Overview showed:

- a tile reading `Runs 28`, noted `Last 30 days, 5 failed`, over a sparkline covering **60** days;
- a delta chip reading `+28 vs the 30 days before` in the good-news tint, although the comparison
  window was empty rather than quiet;
- a panel headed `Run activity, last 7 days` while the window toggle read **30 days**.

Each is defensible in isolation and the figures were arithmetically correct. Together they put
three different spans on one screen with nothing saying so. A dashboard's whole job is to let
someone read a number without auditing it, so this is a correctness problem, not a cosmetic one.

The forces: the answer's shape is fixed and useful; a stat tile is small, so a sparkline has roughly
84px for its readings; a 30-day bar chart cannot carry 30 legible day labels; and a fresh install
must not be told it is growing.

## Decision

**One screen, one span, stated.** Three rules, applied wherever the window appears.

1. **A tile's sparkline covers the window its value and note name, and no more.** `series()` takes
   the window length and slices the last N buckets.
2. **A delta against an empty window is not a delta.** When the previous window has no runs at all,
   the chip says there is nothing to compare against, in the neutral tint. It never reports a trend
   from one reading.
3. **Every panel follows the toggle.** The bar chart draws the window the toggle names; its label
   row thins to a weekly date tick past seven days rather than the panel pinning itself to a span
   the toggle does not mention.

## Options considered

### (a) Sparkline span

| | Current window only | Both windows |
|---|---|---|
| Complexity | Low — one `slice` | Low — already the case |
| Reads correctly | Yes: line, value and note agree | No: line is twice the stated period |
| Shows the delta's origin | No | Yes |
| Legibility at `days=30` | 30 points in 84px | 60 points in 84px |

**Chosen: current window only.** The argument for both windows is that the line shows where the
delta came from. It loses because the delta chip already states the comparison in words, and
because the cost is a label that is silently wrong: nothing on the tile says "60 days". At 60 points
in 84px the extra half is also unreadable, so it buys a misreading and gives up nothing legible.

### (b) An empty comparison window

| | `+28`, as today | Suppress the chip | Say there is nothing to compare |
|---|---|---|---|
| Honest on a fresh install | No | Yes | Yes |
| Explains the gap | No | No | Yes |
| Distinguishable from "quiet" | No | No | Yes |

**Chosen: say there is nothing to compare.** Suppressing is honest but silent, and a reader cannot
tell a missing chip from a chip that failed to load. `0 → 28` and `27 → 28` are different facts and
must not share a sentence. Note this is indistinguishable in the data from a genuinely idle period:
both are `runs: 0`. The wording is therefore about the comparison, not about the server's age.

### (c) The bar panel's span

| | Fixed at 7 days | Follow the toggle |
|---|---|---|
| Agrees with the toggle | No | Yes |
| Label row fits | Yes | Only with thinning |
| Effort | None | Low |

**Chosen: follow the toggle.** The heading did say "last 7 days", so it was not lying — but a panel
that ignores the control directly above it teaches the reader to distrust the control. The label
row was the only thing pinned to seven: the bars already scale through the `viewBox`.

## Consequences

**Easier.** Every span on the screen is the one the toggle names. A new tile gets the behaviour by
passing the window to `series()`. A fresh install reads honestly on its first day.

**Harder.** The answer still carries twice the window and most of it is now unused by the tiles, so
the saving is smaller than it was. Keep it: `previous` is computed from it, and a future sparkline
that *wants* the comparison can ask for the whole array.

**To revisit.** A 30-day sparkline is 30 points in 84px and is near its legible limit. A 90-day
window, if one is ever added, needs a different mark — thinning the series or widening the tile —
not a third silent span.

## Action items

1. [x] `series(days, field, window)` slices to the window; `Overview.jsx` passes it.
2. [x] `countDelta` answers neutrally when the window before is empty.
3. [x] `TrendChart` ticks weekly past seven days; `Activity` and the panel heading take the window.
4. [x] Tests for both helpers, including a window longer than the answer.
5. [x] Apply the same three rules to the project dashboard (board 02) when it is built. Its five
   key figures slice every sparkline with `series(days, field, window)` and take their chips from
   `countDelta`, `rateDelta` and `durationDelta`, so an empty window before still reports nothing
   to compare. Its Run time chart takes `runTimes(days, window)`, which slices the same way: the
   board itself drew 14 days under a toggle reading 7, and that is the one thing in it that was
   not copied. The Pipeline health table carries the window in its `Success, n days` column header
   and the other two panels in their headings, so every heading, axis and column on the screen
   names the window the toggle does. The one mark that names no span is the lamp strip of
   `pipelines[].runs`, whose column reads "Runs, oldest left": the answer does not say how many
   runs it carries or over what period, so the heading claims neither.
