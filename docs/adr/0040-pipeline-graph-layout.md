# ADR 0040: Pipeline graph: layered layout in a pure function, HTML nodes over SVG lines, no dependency

> Status: Accepted 2026-11-01.

## Context

The run page drew stage cards joined by lines; the jobs, and the `dependsOn` between jobs, showed
only in a list. Users asked for one picture of stages and jobs with their edges and live status,
on the run page and on the pipeline page. The page must stay read-only (no visual editor), use the
existing tokens, add no npm package, work at 360px without sideways page scroll, and give each node
an accessible name and a status in words.

## Decision

- **Layout is a pure function** (`web/src/lib/graph.js`, `layoutGraph(plan.stages)`). It puts items
  in columns by `dependsOn` (one column past the deepest dependency), orders each column by the
  average row of its dependencies and then by plan order (fewer crossings, same plan, same picture),
  and returns integer pixel boxes and orthogonal edge paths. Stage lanes sit in columns by the
  stages' `dependsOn`; jobs sit inside their lane in columns by the jobs' `dependsOn`. A cycle (the
  compiler refuses them), a self dependency or an unknown name is ignored, and only forward edges
  are drawn, so a malformed plan cannot hang or crash the page.
- **Painting is HTML over SVG** (`screens/run/Graph.jsx`). Lanes and job nodes are absolutely
  positioned elements, so a job is a real `<button>` with a focus ring, a name and text; the
  edges are `<path>` elements in an `aria-hidden` SVG under them (job edges inside each lane, above its
  background). The graph scrolls inside its own focusable region; the page never scrolls sideways.
- **Status is not re-derived.** Nodes use `statusOf` and the stage cards' edge rule (`track`, moved
  into `edgeTone`), so colours match the cards. A job's node rolls up its timeline instances (matrix
  legs) to the worst status. A click calls the run page's existing `onJob({dispatchId, seq})`.
- **No new API.** The run page uses `run.plan` and the polled timeline. The pipeline page reads
  the newest run (`GET /api/runs?pipelineId=&limit=1`, then the run and its timeline), all `runs.view`.

## Options considered

| Option | Verdict |
|---|---|
| A layout library (dagre, elkjs, reactflow) | Rejected. The input is a layered DAG of at most a few dozen nodes with fixed-size nodes; a layered layout is about 100 lines. A library adds 50 to 500 kB to a bundle that is already over the 500 kB warning, a licence and supply-chain surface, and a pan/zoom/drag model the read-only page does not want. |
| Measure the DOM and draw lines after layout (what the stage cards do) | Rejected for the graph. It needs a layout effect and a resize observer, flickers on first paint, and cannot be unit tested. The stage cards keep it, since their height changes when a card opens. |
| One SVG for everything (nodes as `<g>`) | Rejected. Text wrapping, truncation, focus rings and `button` semantics are free in HTML and awkward in SVG. |
| Compile the YAML for the pipeline page | Deferred ([TD-266](../tech-debt.md#register)). A preview route would fetch from the git host, which `runs.queue` guards today ([ADR 0021](0021-web-ui-spa-embed-and-live-logs.md)); the latest run's plan needs no new permission. |

## Consequences

- Easier: the layout is covered by `node --test` with no DOM; the same component serves both pages;
  status colours and wording cannot drift from the stage cards.
- Harder: a graph of very wide plans is wide (it scrolls in its box); edges that skip a column pass
  behind the lanes in between ([TD-265](../tech-debt.md#register)); a matrix job is one node
  ([TD-267](../tech-debt.md#register)).
- To revisit: the pipeline page shows the plan of the latest run, not the file on the default branch
  ([TD-266](../tech-debt.md#register)). If a graph editor is ever wanted, that is a new decision.
