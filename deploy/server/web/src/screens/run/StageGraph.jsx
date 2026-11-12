// SPDX-License-Identifier: Apache-2.0
//
// StageGraph: the stage cards (docs/web-ui.md section 19, design 5 and 6.4, plan R71, R72, R86).
// Stages sit in dependsOn columns and a 3px line joins each dependency's card to the stage's: live
// into a running stage, bad into a failed one, ok into any other stage that was reached, dashed rule
// into one that was not. A card shows the stage's lamp and name, its progress line and duration, its
// artifacts and the checks it passed, and a toggle that expands it to its jobs and its rerun buttons:
// a completed stage "Rerun just this stage" with "Rerun all jobs" behind an arrow, the last stage
// "Rerun Stage", a failed stage "Rerun failed jobs" and "Rerun all jobs" (lib/run.js rerunButtons).
// A stage that ran more than once says "Attempt 2 of 2" and offers a select of the earlier attempts
// to see their jobs, whose logs open like the current one's. ?stage={name} on the run page (a lamp
// of the runs list) opens that card expanded and scrolls it into view. Below 640px the cards stack and the line runs down beside them, so the page
// never scrolls sideways (R8).
// Props: plan (the run's plan), timeline (current attempts), history (every attempt of every stage,
// the timeline's own stages while no stage was rerun), focus (a stage name to open), approvals (every approval of this run),
// artifacts (the run's), onJob({dispatchId, seq}), onReview (opens the approvals), rerun
// ({runId, runDone, allowed, onDone}).
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { ChevronsUpDown, ClipboardCheck, Archive } from 'lucide-react';
import {
  approvalsLine, approvalsOfAttempt, artifactsLine, attemptLine, attemptsOf, cardLine, checksLine, deploysTo, firstLog, isLastStage, jobName, named, passedLine, rerunButtons, shownAttempt, stageColumns, stageLog,
} from '../../lib/run.js';
import { edgeTone } from '../../lib/graph.js';
import { statusOf } from '../../lib/status.js';
import { Chip } from '../../ui/Chip.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { Icon } from '../../ui/Icon.jsx';
import { OverflowMenu } from '../../ui/OverflowMenu.jsx';
import { Duration } from '../../ui/Time.jsx';
import { RerunDialog } from './Rerun.jsx';

const key = (name) => name.toLowerCase();
const DOT = 4; // px radius of the dot where a line meets a card

// leg is the look of the line into a stage (plan U8).
const TONES = { rule: 'stroke-rule fill-rule', live: 'stroke-live fill-live', bad: 'stroke-bad fill-bad', ok: 'stroke-ok fill-ok' };
function leg(s) {
  const { kind, dashed } = edgeTone(s);
  return dashed ? { tone: TONES[kind], dashed } : { tone: TONES[kind] };
}

export function StageGraph({ plan, timeline, history, focus, approvals, artifacts, onJob, onReview, rerun }) {
  const box = useRef(null);
  const [lines, setLines] = useState([]);
  const live = new Map(timeline.stages.map((s) => [key(s.name), s]));
  const stageOf = (p) => live.get(key(p.name)) ?? { name: p.name, status: 'pending', result: null, jobs: [] };
  const cols = stageColumns(plan.stages);
  const shape = JSON.stringify(timeline.stages.map((s) => [s.name, s.status, s.result, s.waitingReason, s.jobs.length, s.attempt]));

  // Draw each dependsOn edge from card to card as the cards are laid out, in the graph's own
  // coordinates; a card that expands redraws them.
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
          let d;
          let dots;
          if (Math.abs(a.left - b.left) < 4) {
            // stacked: down the gutter under the lamps
            const x = a.left + 25 - o.left;
            const y1 = a.bottom - o.top;
            const y2 = b.top - o.top;
            d = `M${x} ${y1}V${y2}`;
            dots = [[x, y1], [x, y2]];
          } else {
            const ha = from.querySelector('[data-head]').getBoundingClientRect();
            const hb = to.querySelector('[data-head]').getBoundingClientRect();
            const [x1, x2] = [a.right - o.left, b.left - o.left];
            const [y1, y2] = [ha.top + ha.height / 2 - o.top, hb.top + hb.height / 2 - o.top];
            const mid = x1 + (x2 - x1) / 2;
            d = `M${x1} ${y1}H${mid}V${y2}H${x2}`;
            dots = [[x1, y1], [x2, y2]];
          }
          out.push({ id: `${dep}>${p.name}`, d, dots, ...leg(stageOf(p)) });
        }
      }
      const same = (prev) => prev.length === out.length && prev.every((l, i) => l.id === out[i].id && l.d === out[i].d && l.tone === out[i].tone && l.dashed === out[i].dashed);
      setLines((prev) => (same(prev) ? prev : out));
    };
    draw();
    const watch = new ResizeObserver(draw);
    watch.observe(el);
    el.querySelectorAll('[data-stage]').forEach((s) => watch.observe(s));
    return () => watch.disconnect();
  }, [shape]);

  return (
    <div className="overflow-x-auto px-1 pt-1 pb-1.5">
      <div className="relative w-max min-w-full max-sm:w-auto" ref={box}>
        <svg className="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden="true" focusable="false">
          {lines.map((l) => (
            <g key={l.id} className={l.tone}>
              <path d={l.d} fill="none" strokeWidth="3" strokeLinejoin="round" strokeDasharray={l.dashed ? '6 5' : undefined} />
              {l.dots.map(([x, y], i) => (
                <circle key={i} cx={x} cy={y} r={DOT} stroke="none" />
              ))}
            </g>
          ))}
        </svg>
        <ol className="relative flex gap-12 max-sm:flex-col max-sm:gap-9" aria-label="Stages">
          {cols.map((col, i) => (
            <li key={i} className="w-[250px] shrink-0 max-sm:w-auto">
              <ol className="grid gap-6 max-sm:gap-9">
                {col.map((p) => (
                  <Station
                    key={p.name}
                    p={p}
                    plan={plan}
                    s={stageOf(p)}
                    attempts={attemptsOf(history, p.name)}
                    focused={focus != null && key(focus) === key(p.name)}
                    approvals={approvals.filter((a) => key(a.stage) === key(p.name))}
                    artifacts={artifacts.filter((a) => a.stage && key(a.stage) === key(p.name)).length}
                    onJob={onJob}
                    onReview={onReview}
                    rerun={rerun}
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

const LINE = 'flex items-center gap-2';

function Station({ p, plan, s: current, attempts, focused, approvals: all, artifacts, onJob, onReview, rerun }) {
  const id = useId();
  const card = useRef(null);
  const [open, setOpen] = useState(focused);
  useEffect(() => {
    if (focused) card.current?.scrollIntoView({ block: 'center' });
  }, [focused]);
  const [picked, setPicked] = useState(null); // an earlier attempt the card shows
  const [rerunning, setRerunning] = useState(null); // {mode, label} of the confirm dialog
  const s = attempts.length ? shownAttempt(attempts, picked) : current;
  const approvals = approvalsOfAttempt(all, s.attempt); // a card shows the approvals of the attempt it shows
  const { lamp } = statusOf(s);
  const attempt = attemptLine(attempts, s);
  const checks = checksLine(s, approvals);
  const passed = passedLine(s);
  const decided = approvalsLine(approvals);
  const jobs = s.jobs.length ? s.jobs : p.jobs.map((j) => ({ name: j.name, status: 'pending', dispatches: [] }));
  const skipReason = s.result === 'Skipped' && s.jobs.flatMap((j) => j.issues ?? [])[0]?.message;
  const reviewable = approvals.some((a) => a.status === 'pending' && a.canApprove);
  const buttons = rerunButtons({ stage: s, last: isLastStage(plan.stages, p.name), runDone: rerun.runDone, allowed: rerun.allowed });
  const ask = (b) => setRerunning(b);
  const first = stageLog(s); // where the title opens
  return (
    <li ref={card} className={`rounded-ctl border bg-panel ${focused ? 'border-ink' : 'border-rule'}`} data-stage={key(p.name)} aria-current={focused ? 'true' : undefined}>
      <div data-head className="flex items-center gap-2.5 px-3.5 pt-3 pb-1">
        <Icon name={lamp} size={22} />
        <h3 className="min-w-0 flex-1 text-base font-bold font-stretch-[108%] [overflow-wrap:anywhere]">
          {first ? (
            <button
              type="button"
              className="text min-w-0 justify-start text-left text-base font-bold font-stretch-[108%] whitespace-normal no-underline hover:underline [overflow-wrap:anywhere]"
              aria-label={`Open jobs of stage ${named(p.name)}`}
              onClick={() => onJob(first)}
            >
              {named(p.name)}
            </button>
          ) : (
            named(p.name)
          )}
        </h3>
        <button
          type="button"
          className="icon -mr-1.5 h-8 min-h-8 w-8 aria-expanded:bg-tint aria-expanded:text-ink"
          aria-expanded={open}
          aria-controls={id}
          aria-label={`Jobs of ${named(p.name)}`}
          title={open ? 'Collapse stage' : 'Expand stage'}
          onClick={() => setOpen(!open)}
        >
          <ChevronsUpDown size={16} strokeWidth={1.5} aria-hidden="true" />
        </button>
      </div>
      <div className="grid gap-1.5 px-3.5 pb-3 text-[12.5px] text-ink-2">
        {p.dependsOn?.length > 0 && <p className="sr-only">After {p.dependsOn.join(', ')}</p>}
        <p className={`${LINE} justify-between`}>
          <span>{cardLine(s, p.jobs.length)}</span>
          {s.startedAt && (
            <span className="tabular-nums">
              <Duration start={s.startedAt} end={s.finishedAt} />
            </span>
          )}
        </p>
        {checks && (
          <p className="flex flex-wrap items-center gap-1.5">
            <Chip lamp="held">Waiting</Chip>
            {checks}
            {reviewable && (
              <button type="button" className="text text-[12.5px]" onClick={onReview}>
                Review approval
              </button>
            )}
          </p>
        )}
        {attempt && <p className="font-semibold text-ink">{attempt}</p>}
        {artifactsLine(artifacts) && (
          <p className={`${LINE} text-ink`}>
            <Archive size={14} strokeWidth={1.5} aria-hidden="true" />
            {artifactsLine(artifacts)}
          </p>
        )}
        {passed && (
          <p className={`${LINE} text-ink`}>
            <ClipboardCheck size={14} strokeWidth={1.5} aria-hidden="true" />
            {passed}
          </p>
        )}
        {decided && <p>{decided}</p>}
        {skipReason && <p>{skipReason}</p>}
      </div>
      <div id={id} hidden={!open} className="border-t border-rule px-3.5 py-3">
        {attempts.length > 1 && (
          <label className="mb-2.5 flex items-center gap-2 text-[12.5px] font-semibold">
            <span>Show</span>
            <select className="min-h-8 w-auto py-0.5 text-[12.5px]" value={s.attempt ?? 1} aria-label={`Attempt of ${named(p.name)}`} onChange={(e) => setPicked(Number(e.target.value))}>
              {attempts.map((a) => (
                <option key={a.attempt} value={a.attempt}>
                  Attempt {a.attempt}, {statusOf(a).label}
                </option>
              ))}
            </select>
          </label>
        )}
        <ul className="grid gap-1.5 text-[12.5px]" aria-label={`Jobs of ${named(p.name)}`}>
          {jobs.map((j, i) => {
            const log = j.id && firstLog(j);
            return (
              <li key={j.id ?? i} className="flex items-center gap-2">
                <Icon name={statusOf(j).lamp} size={16} />
                {log ? (
                  <button type="button" className="text min-w-0 flex-1 justify-start text-left text-[12.5px] font-normal whitespace-normal no-underline hover:underline [overflow-wrap:anywhere]" onClick={() => onJob(log)}>
                    {jobName(j)}
                  </button>
                ) : (
                  <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{jobName(j)}</span>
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
        {buttons.length > 0 && (
          <div className="mt-3 grid gap-2">
            {buttons.map((b) => (
              <div key={b.mode} className="flex">
                <button type="button" className={`min-w-0 flex-1 ${b.more ? 'rounded-r-none' : ''}`} disabled={!!b.blocked} title={b.blocked} onClick={() => ask(b)}>
                  {b.label}
                </button>
                {b.more && (
                  <OverflowMenu
                    label={`More rerun options for ${named(p.name)}`}
                    className="-ml-px w-9 shrink-0 rounded-l-none px-0"
                    trigger={<Glyph name="chevron" />}
                    items={b.more.map((m) => ({ label: m.label, onSelect: () => ask(m) }))}
                  />
                )}
              </div>
            ))}
          </div>
        )}
      </div>
      {rerunning && (
        <RerunDialog
          runId={rerun.runId}
          stage={p.name}
          mode={rerunning.mode}
          label={rerunning.label}
          environments={deploysTo(plan.stages.find((x) => key(x.name) === key(p.name)))}
          onClose={() => setRerunning(null)}
          onDone={rerun.onDone}
        />
      )}
    </li>
  );
}
