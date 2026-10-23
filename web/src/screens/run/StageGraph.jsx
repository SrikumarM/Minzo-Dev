// SPDX-License-Identifier: Apache-2.0
//
// StageGraph: the track (docs/web-ui.md section 19, plan R71, R72, R86). Stages are cards in
// dependsOn columns, joined by a drawn line from each dependency: solid into a stage that was
// reached, dashed into one that was not. A card shows the stage's status, its job progress,
// duration, artifact count and approvals, and expands to list its jobs; it has no rerun control
// (R72). Below 640px the columns stack and the line runs top to bottom, so the page never scrolls
// sideways (R8).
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

export function StageGraph({ plan, timeline, approvals, artifacts, onJob }) {
  const box = useRef(null);
  const [lines, setLines] = useState([]);
  const live = new Map(timeline.stages.map((s) => [key(s.name), s]));
  const stageOf = (p) => live.get(key(p.name)) ?? { name: p.name, status: 'pending', result: null, jobs: [] };
  const cols = stageColumns(plan.stages);
  const shape = JSON.stringify(timeline.stages.map((s) => [s.name, s.status, s.result, s.waitingReason, s.jobs.length]));

  // Draw each dependsOn edge between the cards as they are laid out, in the track's own
  // coordinates, at the height of the cards' lamps; a card that expands redraws them.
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
          const a = from.getBoundingClientRect();
          const b = to.getBoundingClientRect();
          const la = from.querySelector('.lamp').getBoundingClientRect();
          const lb = to.querySelector('.lamp').getBoundingClientRect();
          const dashed = track(stageOf(p)).into !== 'ran';
          let d;
          if (Math.abs(a.left - b.left) < 4) {
            const x = la.left + la.width / 2 - o.left;
            d = `M${x} ${a.bottom - o.top}V${b.top - o.top}`;
          } else {
            const y1 = la.top + la.height / 2 - o.top;
            const y2 = lb.top + lb.height / 2 - o.top;
            const x2 = b.left - o.left;
            const mid = x2 - 24;
            d = `M${a.right - o.left} ${y1}H${mid}V${y2}H${x2}`;
          }
          out.push({ id: `${dep}>${p.name}`, d, dashed });
        }
      }
      setLines(out);
    };
    draw();
    const watch = new ResizeObserver(draw);
    watch.observe(el);
    el.querySelectorAll('.station').forEach((s) => watch.observe(s));
    return () => watch.disconnect();
  }, [shape]);

  return (
    <div className="track-frame">
      <div className="track-inner" ref={box}>
        <svg className="track-lines" aria-hidden="true" focusable="false">
          {lines.map((l) => (
            <path key={l.id} d={l.d} className={l.dashed ? 'dashed' : undefined} />
          ))}
        </svg>
        <ol className="track" aria-label="Stages">
          {cols.map((col, i) => (
            <li key={i} className="track-col">
              <ol>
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
    <li className="station" data-stage={key(p.name)}>
      <div className="station-head">
        <Icon name={lamp} />
        <h3 className="station-name">{named(p.name)}</h3>
      </div>
      <div className="station-body">
        {p.dependsOn?.length > 0 && <p className="sr-only">After {p.dependsOn.join(', ')}</p>}
        {checks ? (
          <p className="station-wait">
            <Chip lamp="held">Waiting</Chip>
            {checks}
          </p>
        ) : (
          <p>{label}</p>
        )}
        {progress !== label && <p>{progress}</p>}
        {s.startedAt && <p className="muted">{elapsed(s.startedAt, s.finishedAt)}</p>}
        {artifacts > 0 && <p className="muted">{artifacts === 1 ? '1 artifact' : `${artifacts} artifacts`}</p>}
        {decided && <p className="muted">{decided}</p>}
        {skipReason && <p className="muted">{skipReason}</p>}
        <button type="button" className="text station-toggle" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
          <Glyph name="chevron" />
          Jobs<span className="sr-only"> of {named(p.name)}</span>
        </button>
        <ul id={id} className="station-jobs" aria-label={`Jobs of ${named(p.name)}`} hidden={!open}>
          {jobs.map((j, i) => {
            const log = j.id && firstLog(j);
            return (
              <li key={j.id ?? i}>
                <Icon name={statusOf(j).lamp} />
                {log ? (
                  <button type="button" className="text" onClick={() => onJob(log)}>
                    {jobName(j)}
                  </button>
                ) : (
                  <span>{jobName(j)}</span>
                )}
                <span className="muted">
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
