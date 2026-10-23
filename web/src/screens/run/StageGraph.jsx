// SPDX-License-Identifier: Apache-2.0
//
// StageGraph: the track (docs/web-ui.md section 19, plan R71, R72, R86), the run page's one bold
// mark. Stages sit in dependsOn columns; each stop is the stage's lamp, and a 4px rail runs from
// each dependency's lamp to the stage's: live into a running stage, bad into a failed one, ok into
// any other stage that was reached, dashed rule into one that was not (stages after a failed one
// are not reached, so the rail ends at it). A stop shows the stage's name, its status, job
// progress, duration, artifact count and approvals, and expands to list its jobs; it has no rerun
// control (R72). Below 640px the columns stack and the rail runs top to bottom beside the stops,
// so the page never scrolls sideways (R8).
// Props: plan (the run's plan), timeline, approvals (every approval of this run), artifacts (the
// run's), onJob({dispatchId, seq}): opens a job's log.
import { useId, useLayoutEffect, useRef, useState } from 'react';
import { approvalsLine, checksLine, jobName, jobsLine, named, stageColumns, track } from '../../lib/run.js';
import { statusOf } from '../../lib/status.js';
import { elapsed } from '../../lib/time.js';
import { Chip } from '../../ui/Chip.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { Icon } from '../../ui/Icon.jsx';
import { Duration } from '../../ui/Time.jsx';

const key = (name) => name.toLowerCase();
const GAP = 4; // px of paper between a lamp and the rail

// leg is the look of the rail into a stage (plan U8).
function leg(s) {
  if (track(s).into !== 'ran') return { tone: 'stroke-rule', dashed: true };
  if (s.status === 'running') return { tone: 'stroke-live' };
  if (s.status === 'completed' && s.result === 'Failed') return { tone: 'stroke-bad' };
  return { tone: 'stroke-ok' };
}

export function StageGraph({ plan, timeline, approvals, artifacts, onJob }) {
  const box = useRef(null);
  const [lines, setLines] = useState([]);
  const live = new Map(timeline.stages.map((s) => [key(s.name), s]));
  const stageOf = (p) => live.get(key(p.name)) ?? { name: p.name, status: 'pending', result: null, jobs: [] };
  const cols = stageColumns(plan.stages);
  const shape = JSON.stringify(timeline.stages.map((s) => [s.name, s.status, s.result, s.waitingReason, s.jobs.length]));

  // Draw each dependsOn edge from lamp to lamp as the stops are laid out, in the track's own
  // coordinates; a stop that expands redraws them.
  useLayoutEffect(() => {
    const el = box.current;
    const draw = () => {
      const o = el.getBoundingClientRect();
      const at = (name) => el.querySelector(`[data-stage="${CSS.escape(key(name))}"]`);
      const out = [];
      for (const p of plan.stages) {
        const to = at(p.name);
        for (const dep of p.dependsOn ?? []) {
          const from = at(dep);
          if (!from || !to) continue;
          const la = from.querySelector('[data-lamp]').getBoundingClientRect();
          const lb = to.querySelector('[data-lamp]').getBoundingClientRect();
          let d;
          if (Math.abs(la.left - lb.left) < 4) {
            // stacked: down the gutter under the lamps
            const x = la.left + la.width / 2 - o.left;
            d = `M${x} ${la.bottom + GAP - o.top}V${lb.top - GAP - o.top}`;
          } else {
            const y1 = la.top + la.height / 2 - o.top;
            const y2 = lb.top + lb.height / 2 - o.top;
            const x2 = lb.left - GAP - o.left;
            d = `M${la.right + GAP - o.left} ${y1}H${x2 - 16}V${y2}H${x2}`;
          }
          out.push({ id: `${dep}>${p.name}`, d, ...leg(stageOf(p)) });
        }
      }
      const same = (prev) =>
        prev.length === out.length && prev.every((l, i) => l.id === out[i].id && l.d === out[i].d && l.tone === out[i].tone && l.dashed === out[i].dashed);
      setLines((prev) => (same(prev) ? prev : out));
    };
    draw();
    const watch = new ResizeObserver(draw);
    watch.observe(el);
    el.querySelectorAll('[data-stage]').forEach((s) => watch.observe(s));
    return () => watch.disconnect();
  }, [shape]);

  return (
    <div className="overflow-x-auto pt-1 pb-1.5">
      <div className="relative w-max min-w-full max-sm:w-auto" ref={box}>
        <svg className="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden="true" focusable="false">
          {lines.map((l) => (
            <path
              key={l.id}
              d={l.d}
              className={l.tone}
              fill="none"
              strokeWidth="4"
              strokeLinecap={l.dashed ? 'butt' : 'round'}
              strokeLinejoin="round"
              strokeDasharray={l.dashed ? '6 6' : undefined}
            />
          ))}
        </svg>
        <ol className="relative flex gap-6 max-sm:flex-col" aria-label="Stages">
          {cols.map((col, i) => (
            <li key={i} className="w-[210px] shrink-0 grow max-sm:w-auto">
              <ol className="grid gap-6">
                {col.map((p) => (
                  <Station
                    key={p.name}
                    p={p}
                    s={stageOf(p)}
                    approvals={approvals.filter((a) => key(a.stage) === key(p.name))}
                    artifacts={artifacts.filter((a) => a.stage && key(a.stage) === key(p.name)).length}
                    onJob={onJob}
                  />
                ))}
              </ol>
            </li>
          ))}
        </ol>
      </div>
    </div>
  );
}

// firstLog is where a job's log opens: its first failed step, else its first dispatch.
function firstLog(job) {
  for (const d of job.dispatches) {
    const s = d.steps.find((x) => x.result === 'Failed');
    if (s) return { dispatchId: d.id, seq: s.seq };
  }
  return job.dispatches[0] && { dispatchId: job.dispatches[0].id, seq: null };
}

function Station({ p, s, approvals, artifacts, onJob }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const { label, lamp } = statusOf(s);
  const progress = jobsLine(s, p.jobs.length);
  const checks = checksLine(s, approvals);
  const decided = approvalsLine(approvals);
  const jobs = s.jobs.length ? s.jobs : p.jobs.map((j) => ({ name: j.name, status: 'pending', dispatches: [] }));
  const skipReason = s.result === 'Skipped' && s.jobs.flatMap((j) => j.issues ?? [])[0]?.message;
  return (
    <li className="flex gap-x-3 gap-y-2.5 sm:flex-col" data-stage={key(p.name)}>
      {/* the stop: its paper disc hides a rail that passes behind it */}
      <span className="flex size-[26px] shrink-0 rounded-full bg-paper">
        <Icon name={lamp} size={26} />
      </span>
      <div className="min-w-0 flex-1">
        <h3 className="text-base font-bold font-stretch-[108%] [overflow-wrap:anywhere]">{named(p.name)}</h3>
        <div className="mt-0.5 grid gap-0.5 text-[12.5px] text-ink-2">
          {p.dependsOn?.length > 0 && <p className="sr-only">After {p.dependsOn.join(', ')}</p>}
          {checks ? (
            <p className="flex flex-wrap items-center gap-1.5">
              <Chip lamp="held">Waiting</Chip>
              {checks}
            </p>
          ) : (
            <p>{label}</p>
          )}
          {progress !== label && <p>{progress}</p>}
          {s.startedAt && <p className="tabular-nums">{elapsed(s.startedAt, s.finishedAt)}</p>}
          {artifacts > 0 && <p>{artifacts === 1 ? '1 artifact' : `${artifacts} artifacts`}</p>}
          {decided && <p>{decided}</p>}
          {skipReason && <p>{skipReason}</p>}
        </div>
        <button
          type="button"
          className="text mt-1.5 gap-1 text-[12.5px] aria-expanded:[&>svg]:rotate-180"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => setOpen(!open)}
        >
          <Glyph name="chevron" size={14} />
          Jobs<span className="sr-only"> of {named(p.name)}</span>
        </button>
        <ul id={id} className="mt-1.5 grid gap-1 text-[12.5px]" aria-label={`Jobs of ${named(p.name)}`} hidden={!open}>
          {jobs.map((j, i) => {
            const log = j.id && firstLog(j);
            return (
              <li key={j.id ?? i} className="flex flex-wrap items-center gap-x-1.5">
                <Icon name={statusOf(j).lamp} size={14} />
                {log ? (
                  <button type="button" className="text text-left text-[12.5px] whitespace-normal" onClick={() => onJob(log)}>
                    {jobName(j)}
                  </button>
                ) : (
                  <span className="font-semibold">{jobName(j)}</span>
                )}
                <span className="text-ink-2">
                  {statusOf(j).label}
                  {j.startedAt && (
                    <>
                      , <Duration start={j.startedAt} end={j.finishedAt} />
                    </>
                  )}
                </span>
              </li>
            );
          })}
        </ul>
      </div>
    </li>
  );
}
