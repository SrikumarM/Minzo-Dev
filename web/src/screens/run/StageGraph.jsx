// SPDX-License-Identifier: Apache-2.0
//
// StageGraph: the track (docs/web-ui.md section 19). Stages are stations in dependsOn columns,
// joined by a drawn line from each dependency: solid into a stage that was reached, dashed into
// one that was not. Below 640px the columns stack and the line runs top to bottom.
// Props: plan (the run's plan), timeline, approvals (pending approvals of this run), onDecided.
import { useLayoutEffect, useRef, useState } from 'react';
import { jobName, named, stageColumns, stageTimes, track } from '../../lib/run.js';
import { statusOf } from '../../lib/status.js';
import { elapsed } from '../../lib/time.js';
import { ApprovalDialog } from '../../ui/ApprovalDialog.jsx';
import { Icon } from '../../ui/Icon.jsx';
import { Status } from '../../ui/Status.jsx';

const key = (name) => name.toLowerCase();

export function StageGraph({ plan, timeline, approvals, onDecided }) {
  const box = useRef(null);
  const [lines, setLines] = useState([]);
  const [deciding, setDeciding] = useState(null);
  const live = new Map(timeline.stages.map((s) => [key(s.name), s]));
  const stageOf = (p) => live.get(key(p.name)) ?? { name: p.name, status: 'pending', result: null, jobs: [] };
  const cols = stageColumns(plan.stages);
  const shape = JSON.stringify(timeline.stages.map((s) => [s.name, s.status, s.result, s.waitingReason, s.jobs.length])) + approvals.length;

  // Draw each dependsOn edge between the lamps as they are laid out, in the track's own coordinates.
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
          const a = from.querySelector('.lamp').getBoundingClientRect();
          const b = to.querySelector('.lamp').getBoundingClientRect();
          const name = from.querySelector('.station-name').getBoundingClientRect();
          const dashed = track(stageOf(p)).into !== 'ran';
          let d;
          if (Math.abs(a.left - b.left) < 4) {
            const x = a.left + a.width / 2 - o.left;
            d = `M${x} ${a.bottom - o.top + 2}V${b.top - o.top - 2}`;
          } else {
            const y1 = a.top + a.height / 2 - o.top;
            const y2 = b.top + b.height / 2 - o.top;
            const x2 = b.left - o.left - 4;
            const mid = x2 - 20;
            d = `M${name.right - o.left + 8} ${y1}H${mid}V${y2}H${x2}`;
          }
          out.push({ id: `${dep}>${p.name}`, d, dashed });
        }
      }
      setLines(out);
    };
    draw();
    const watch = new ResizeObserver(draw);
    watch.observe(el);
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
                    onApprove={(a) => setDeciding(a)}
                  />
                ))}
              </ol>
            </li>
          ))}
        </ol>
      </div>
      {deciding && <ApprovalDialog approval={deciding} decision="approve" onClose={() => setDeciding(null)} onDone={onDecided} />}
    </div>
  );
}

function Station({ p, s, approvals, onApprove }) {
  const { label, lamp } = statusOf(s);
  const { start, end } = stageTimes(s);
  const envs = [...new Set(p.jobs.map((j) => j.environment?.name).filter(Boolean))];
  const jobs = s.jobs.length ? s.jobs : p.jobs.map((j) => ({ name: j.name, status: 'pending' }));
  const skipReason = s.result === 'Skipped' && s.jobs.flatMap((j) => j.issues ?? [])[0]?.message;
  return (
    <li className="station" data-stage={key(p.name)}>
      <div className="station-head">
        <Icon name={lamp} />
        <h3 className="station-name">{named(p.name)}</h3>
      </div>
      <div className="station-body">
        {p.dependsOn?.length > 0 && <p className="sr-only">After {p.dependsOn.join(', ')}</p>}
        <p>
          {label}
          {start && <span className="muted">, {elapsed(start, end)}</span>}
        </p>
        {s.status === 'waiting' &&
          s.waitingReason === 'approval' &&
          approvals.map((a) => (
            <div key={a.id} className="station-gate">
              <a href="/approvals">
                Pending approval: {a.environment ?? `job ${a.job}`}, {a.approvals} of {a.minApprovals}
              </a>
              {a.canApprove && (
                <button type="button" className="primary" onClick={() => onApprove(a)}>
                  Approve & Release
                </button>
              )}
            </div>
          ))}
        {s.status === 'waiting' && s.waitingReason === 'lock' && (
          <p className="station-gate">{envs.length ? `Waiting for lock on ${envs.join(', ')}` : 'Waiting for lock'}</p>
        )}
        {skipReason && <p className="muted">{skipReason}</p>}
        <ul className="station-jobs" aria-label={`Jobs of ${named(p.name)}`}>
          {jobs.map((j, i) => (
            <li key={j.id ?? i}>
              <Status status={j.status} result={j.result} compact />
              <span>{jobName(j)}</span>
            </li>
          ))}
        </ul>
      </div>
    </li>
  );
}
