// SPDX-License-Identifier: Apache-2.0
//
// PipelineGraph: the pipeline as a read-only graph (docs/web-ui.md section 6, ADR 0040). Each stage is
// a lane in a dependsOn column, holding its jobs in columns by their own dependsOn; a 3px line joins
// each dependency to the node that waits for it (live into a running node, bad into a failed one, ok
// into any other that was reached, dashed rule into one that was not), as in the stage cards. A job
// is a button with its lamp, name and status in words; it opens the job's log through onJob. A job
// with several instances (matrix legs) is one node with the worst status and "N instances".
// The layout is lib/graph.js; this paints it with HTML nodes over SVG lines, so the page never grows
// sideways: the graph scrolls inside its own box, which a keyboard reaches.
// Props: plan (a run's plan), timeline (current attempts; stages without a row read as queued),
// onJob({dispatchId, seq}).
import { useMemo } from 'react';
import { SIZE, edgeTone, jobNode, layoutGraph } from '../../lib/graph.js';
import { firstLog, named } from '../../lib/run.js';
import { statusOf } from '../../lib/status.js';
import { Icon } from '../../ui/Icon.jsx';
import { Duration } from '../../ui/Time.jsx';

const key = (n) => n.toLowerCase();
const STROKE = { rule: 'stroke-rule fill-rule', live: 'stroke-live fill-live', bad: 'stroke-bad fill-bad', ok: 'stroke-ok fill-ok' };
// the bar on a job's left edge carries its state next to the lamp and the words
const BAR = { queued: 'border-l-rule', running: 'border-l-live', succeeded: 'border-l-ok', issues: 'border-l-warn', failed: 'border-l-bad', canceled: 'border-l-idle', skipped: 'border-l-rule', held: 'border-l-wait', waiting: 'border-l-wait' };

function Edges({ edges, toneOf }) {
  return (
    <svg className="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden="true" focusable="false">
      {edges.map((e) => {
        const { kind, dashed } = edgeTone(toneOf(e.to));
        return (
          <g key={e.id} className={STROKE[kind]} data-edge={e.id} data-tone={kind}>
            <path d={e.d} fill="none" strokeWidth="3" strokeLinejoin="round" strokeDasharray={dashed ? '6 5' : undefined} />
            {e.dots.map(([x, y], i) => (
              <circle key={i} cx={x} cy={y} r="4" stroke="none" />
            ))}
          </g>
        );
      })}
    </svg>
  );
}

export function PipelineGraph({ plan, timeline, onJob }) {
  const g = useMemo(() => layoutGraph(plan.stages), [plan]);
  const live = new Map(timeline.stages.map((s) => [key(s.name), s]));
  const planBy = new Map(plan.stages.map((s) => [key(s.name), s]));
  const stateOf = (k) => live.get(k) ?? { name: k, status: 'pending', result: null, jobs: [] };
  return (
    <div className="overflow-x-auto px-1 pt-1 pb-1.5" role="region" aria-label="Pipeline graph" tabIndex={0}>
      <div className="relative" style={{ width: g.width, height: g.height }}>
        <Edges edges={g.edges} toneOf={stateOf} />
        {g.stages.map((st) => {
          const p = planBy.get(st.key);
          const s = stateOf(st.key);
          const { label, lamp } = statusOf(s);
          const jobBy = new Map(p.jobs.map((j) => [key(j.name), j]));
          const nodes = new Map(st.jobs.map((n) => [n.key, jobNode(jobBy.get(n.key), s)]));
          return (
            <section key={st.key} data-stage={st.key} data-lamp={lamp} className="absolute rounded-ctl border border-rule bg-panel" style={{ left: st.x, top: st.y, width: st.w, height: st.h }}>
              <header className="flex items-center gap-2 px-3" style={{ height: SIZE.head }}>
                <Icon name={lamp} size={18} />
                <h3 className="min-w-0 flex-1 truncate text-[length:calc(13.5px*var(--ui-scale))] font-bold" title={named(st.name)}>
                  {named(st.name)}
                </h3>
                <span className="shrink-0 text-xs text-ink-2">{label}</span>
              </header>
              {p.dependsOn?.length > 0 && <p className="sr-only">After {p.dependsOn.join(', ')}</p>}
              <Edges edges={st.edges} toneOf={(k) => nodes.get(k)} />
              {st.jobs.map((n) => {
                const node = nodes.get(n.key);
                const pj = jobBy.get(n.key);
                const js = statusOf(node);
                const withLog = node.instances.filter((j) => j.dispatches.length);
                const first = withLog.find((j) => j.result === 'Failed') ?? withLog[0];
                const log = first && firstLog(first);
                const many = node.instances.length > 1 ? `${node.instances.length} instances` : null;
                const after = n.after.length ? `, after ${n.after.join(', ')}` : '';
                const started = node.instances.map((j) => j.startedAt).filter(Boolean).sort()[0];
                const ended = node.status === 'completed' ? node.instances.map((j) => j.finishedAt).filter(Boolean).sort().at(-1) : null;
                return (
                  <button
                    key={n.key}
                    type="button"
                    data-job={`${st.key}/${n.key}`}
                    data-lamp={js.lamp}
                    aria-label={`Job ${named(pj.name)}, ${js.label}${many ? `, ${many}` : ''}${after}${log ? '' : ', no log yet'}`}
                    aria-disabled={!log}
                    title={log ? 'Open the log' : 'No log yet'}
                    onClick={() => log && onJob(log)}
                    className={`absolute min-h-0 min-w-0 justify-start gap-2 border-l-[3px] bg-paper px-2 py-0 text-left font-normal ${BAR[js.lamp] ?? 'border-l-rule'} ${log ? '' : 'cursor-default hover:bg-paper'}`}
                    style={{ left: n.x, top: n.y, width: n.w, height: n.h }}
                  >
                    <Icon name={js.lamp} size={16} />
                    <span className="grid min-w-0 flex-1 text-code leading-snug">
                      <span className="truncate font-semibold">{named(pj.name)}</span>
                      <span className="truncate text-ink-2">
                        {js.label}
                        {many && `, ${many}`}
                        {started && (
                          <>
                            , <Duration start={started} end={ended} />
                          </>
                        )}
                      </span>
                    </span>
                  </button>
                );
              })}
            </section>
          );
        })}
      </div>
    </div>
  );
}
