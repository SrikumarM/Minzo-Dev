// SPDX-License-Identifier: Apache-2.0
//
// Jobs: the jobs view of a run (docs/web-ui.md section 6, ADR 0026): on the left the stage, job,
// dispatch and step list, on the right the dark log pane (JobPane). A step or a job opens in the
// pane. A deployment job with VM targets shows one row per batch and one cell per target, with its
// on.failure and on.success dispatches under the target. The bar between the two (Splitter) changes
// their widths. Below 640px the list and the pane are two screens. A link with #step=3&line=20 (and &dispatch=N when the run has more than one dispatch)
// opens that step at that line.
// Props: run, timeline, picked ({dispatchId, seq; seq null: the job itself; message: an error issue
// to open at}), onPick({dispatchId, seq}); and optionally pipeline (its name, under the title),
// onBack (shows the back arrow of the list) and onArtifacts (to show the run's artifacts). The run page
// of M14d passes no run: the title is then just "Jobs".
import { useCallback, useEffect, useRef, useState } from 'react';
import { ChevronRight } from 'lucide-react';
import { parseAnchor } from '../../lib/logs.js';
import { attemptsOf, dispatchGrid, firstLog, jobName, named, shortBranch } from '../../lib/run.js';
import { statusOf } from '../../lib/status.js';
import { Glyph } from '../../ui/Glyph.jsx';
import { Splitter } from '../../ui/Splitter.jsx';
import { Status } from '../../ui/Status.jsx';
import { Duration } from '../../ui/Time.jsx';
import { JobPane } from './JobPane.jsx';

const HOOKS = { job: 'Job', lifecycle: 'Lifecycle', on_failure: 'On failure', on_success: 'On success' };

// a row of the list that opens something; the open one is barred and tinted
const ROW =
  'flex min-h-0 min-w-0 flex-1 items-center justify-start gap-2 whitespace-normal rounded-none border-0 border-l-[3px] border-transparent py-[7px] pr-4 text-left text-sm font-normal hover:bg-tint aria-[current=true]:border-ink aria-[current=true]:bg-tint aria-[current=true]:font-semibold max-sm:min-h-11 focus-visible:-outline-offset-2';

// find locates a picked dispatch in the timeline.
function find(timeline, dispatchId) {
  for (const stage of timeline.stages) {
    for (const job of stage.jobs) {
      const dispatch = job.dispatches.find((d) => d.id === dispatchId);
      if (dispatch) return { stage, job, dispatch };
    }
  }
  return null;
}

// the pane's title: the job, with its dispatch's part when the job has several
const labelOf = (job, d) => (job.dispatches.length > 1 ? `${jobName(job)}, ${HOOKS[d.hook] ?? d.hook}${d.resource ? ` on ${d.resource}` : ''}` : jobName(job));

export function Jobs({ run, timeline, history = [], picked, onPick, pipeline, onBack, onArtifacts }) {
  const all = timeline.stages.flatMap((s) => s.jobs.flatMap((j) => j.dispatches));
  const multi = all.length > 1;
  const soleJob = timeline.stages.reduce((n, s) => n + s.jobs.length, 0) === 1;
  const [pane, setPane] = useState(Boolean(picked?.at) || Boolean(parseAnchor(location.hash))); // phone: the pane is the screen
  const [folded, setFolded] = useState(() => new Map()); // list rows the reader opened or closed
  const [live, setLive] = useState(null); // {id, steps}: the open dispatch's step records from its stream
  const [anchor, setAnchor] = useState(() => parseAnchor(location.hash));
  const seen = useRef(picked?.at ? anchor : null); // a step the user opened wins over the link the page came with
  const onLive = useCallback((id, steps) => setLive({ id, steps }), []);

  useEffect(() => {
    const moved = () => setAnchor(parseAnchor(location.hash));
    addEventListener('hashchange', moved);
    return () => removeEventListener('hashchange', moved);
  }, []);
  useEffect(() => {
    if (picked?.at) setPane(true);
  }, [picked?.at]);

  // a link to a step: pick its dispatch once the timeline has it
  useEffect(() => {
    if (!anchor || seen.current === anchor) return;
    const has = (d) => d.steps.some((s) => s.seq === anchor.step);
    const d = all.find((x) => x.id === anchor.dispatch) ?? all.find((x) => x.id === picked?.dispatchId && has(x)) ?? all.find(has);
    if (!d) return;
    seen.current = anchor;
    setPane(true);
    onPick({ dispatchId: d.id, seq: anchor.step });
  }, [anchor, timeline]);

  const found = picked && find(timeline, picked.dispatchId);
  const open = (p) => {
    setPane(true);
    onPick(p);
  };
  const keys = (e) => {
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (!step) return;
    const rows = [...e.currentTarget.querySelectorAll('[data-row]')];
    const next = rows[rows.indexOf(document.activeElement) + step];
    if (next) {
      e.preventDefault();
      next.focus();
    }
  };
  const fold = (key, dflt) => (folded.has(key) ? folded.get(key) : dflt);
  const flip = (key, dflt) => setFolded((m) => new Map(m).set(key, !(m.has(key) ? m.get(key) : dflt)));

  const sub = pipeline ?? (run && shortBranch(run.sourceBranch));
  const where = { picked, open, fold, flip, live, soleJob };
  return (
    <div data-split className="grid h-[min(calc(80dvh/var(--zoom)),820px)] min-h-[420px] overflow-hidden rounded-panel border border-rule bg-panel shadow-card max-sm:h-[calc(calc(100dvh/var(--zoom))-150px)] sm:grid-cols-[clamp(200px,var(--split,320px),calc(100%-320px))_minmax(0,1fr)]">
      <nav aria-label="Jobs" className={`min-h-0 overflow-y-auto border-rule py-3 sm:border-r ${pane ? 'max-sm:hidden' : ''}`} onKeyDown={keys}>
        <div className="mb-3 flex items-start gap-1 px-4">
          {onBack && (
            <button type="button" className="icon -ml-2 shrink-0" aria-label="Back to the run summary" onClick={onBack}>
              <Glyph name="back" />
            </button>
          )}
          <div className="min-w-0">
            <h2 className="text-lg font-bold font-stretch-[112%] [overflow-wrap:anywhere]">{run ? `Jobs in run #${run.buildNumber}` : 'Jobs'}</h2>
            {sub && (
              <p className="truncate text-sm text-ink-2" title={sub}>
                {sub}
              </p>
            )}
          </div>
        </div>
        {timeline.stages.length === 0 ? (
          <p className="px-4 text-ink-2">The run has not started a stage yet.</p>
        ) : (
          <ul>
            {timeline.stages.map((s) => {
              // every attempt of this stage (ADR 0026); more than one means it was rerun.
              const atts = attemptsOf(history, s.name);
              const multiAtt = atts.length > 1;
              // Switch the jobs shown for this stage to the chosen attempt by opening that attempt's
              // first log: onPick sets sel.dispatchId, and withAttempt swaps this stage's jobs in.
              const switchTo = (n) => {
                const row = atts.find((a) => (a.attempt ?? 1) === n);
                const job = row?.jobs.find((j) => j.dispatches.length);
                const f = job && firstLog(job);
                if (f) onPick(f);
              };
              return (
              <li key={s.id} className="mt-3 first:mt-0">
                {(timeline.stages.length > 1 || multiAtt) && (
                  <div className="flex items-center gap-2 px-4 pb-1 text-sm font-bold">
                    <Status status={s.status} result={s.result} reason={s.waitingReason} compact />
                    <span className="min-w-0 flex-1 truncate" title={named(s.name)}>
                      {named(s.name)}
                    </span>
                    {multiAtt && (
                      <select
                        className="min-h-7 w-auto shrink-0 py-0.5 text-xs font-normal"
                        value={s.attempt ?? 1}
                        aria-label={`Attempt of ${named(s.name)}`}
                        onChange={(e) => switchTo(Number(e.target.value))}
                      >
                        {atts.map((a) => (
                          <option key={a.attempt} value={a.attempt}>
                            Attempt {a.attempt}, {statusOf(a).label}
                          </option>
                        ))}
                      </select>
                    )}
                  </div>
                )}
                <ul>
                  {s.jobs.map((j) => (
                    <JobRow key={j.id} job={j} {...where} />
                  ))}
                </ul>
              </li>
              );
            })}
          </ul>
        )}
      </nav>
      <div className={`relative min-h-0 min-w-0 ${pane ? '' : 'max-sm:hidden'}`}>
        <Splitter name="ci.jobsWidth" label="Width of the jobs list" />
        {found ? (
          <JobPane
            key={found.dispatch.id}
            run={run}
            job={found.job}
            dispatch={found.dispatch}
            label={labelOf(found.job, found.dispatch)}
            seq={picked.seq ?? null}
            line={anchor && anchor.step === picked.seq && (anchor.dispatch ?? found.dispatch.id) === found.dispatch.id ? anchor.line : null}
            target={picked.message != null ? picked : null}
            multi={multi}
            onOpen={(seq) => open({ dispatchId: found.dispatch.id, seq })}
            onBack={() => setPane(false)}
            onLive={onLive}
            onArtifacts={onArtifacts}
          />
        ) : (
          <section aria-label="Log" className="h-full bg-log px-4 py-6 text-log-ink">
            <button type="button" className="icon -ml-2 mb-3 text-log-dim sm:hidden" aria-label="Back to jobs" onClick={() => setPane(false)}>
              <Glyph name="back" />
            </button>
            <p className="text-log-dim">Select a step or a job to read its log.</p>
          </section>
        )}
      </div>
    </div>
  );
}

// the chevron that folds a row, beside the row's own button
function Fold({ open, label, onClick }) {
  return (
    <button type="button" className="icon -mr-1 shrink-0 self-center" aria-label={`${open ? 'Collapse' : 'Expand'} ${label}`} aria-expanded={open} onClick={onClick}>
      <ChevronRight size={16} strokeWidth={1.5} aria-hidden="true" className={`transition-transform ${open ? 'rotate-90' : ''}`} />
    </button>
  );
}

function JobRow({ job: j, picked, open, fold, flip, live, soleJob }) {
  const grid = dispatchGrid(j.dispatches);
  const sole = !grid && j.dispatches.length === 1 ? j.dispatches[0] : null;
  const key = `job:${j.id}`;
  const here = j.dispatches.some((d) => d.id === picked?.dispatchId);
  const dflt = here || j.status === 'running' || soleJob;
  const shown = fold(key, dflt);
  const name = jobName(j);
  const rest = { picked, open, fold, flip, live };
  return (
    <li>
      <div className="flex items-stretch pl-2">
        <Fold open={shown} label={name} onClick={() => flip(key, dflt)} />
        <button
          type="button"
          data-row
          className={`${ROW} pl-1.5`}
          aria-current={sole && picked?.dispatchId === sole.id && picked.seq == null ? 'true' : undefined}
          onClick={() => (sole ? (open({ dispatchId: sole.id, seq: null }), !shown && flip(key, dflt)) : flip(key, dflt))}
        >
          <Status status={queuedJob(j) ? 'queued' : j.status} result={j.result} compact />
          <span className="min-w-0 flex-1 truncate font-semibold" title={name}>
            {name}
          </span>
          <span className="text-xs text-ink-2">
            <Duration start={agentStart(j)} end={j.finishedAt} />
          </span>
        </button>
      </div>
      {shown && (
        <>
          {sole && <Steps d={sole} indent={1} {...rest} />}
          {grid && (
            <ol>
              {grid.map((b) => (
                <li key={b.batchNo} className="border-b border-rule py-1.5 last:border-b-0">
                  <p className="px-4 text-xs font-semibold text-ink-2">
                    Batch {b.batchNo}
                    {b.targets.every((t) => t.dispatches.every((d) => d.result === 'Skipped')) && ', skipped'}
                  </p>
                  <ul>
                    {b.targets.map((t) => (
                      <li key={t.resource} className="min-w-0">
                        <p className="truncate px-4 pt-1 text-sm font-semibold" title={t.resource}>
                          {t.resource}
                        </p>
                        <ul>
                          {t.dispatches.map((d) => (
                            <Dispatch key={d.id} d={d} {...rest} />
                          ))}
                        </ul>
                      </li>
                    ))}
                  </ul>
                </li>
              ))}
            </ol>
          )}
          {!grid && !sole && (
            <ul>
              {j.dispatches.map((d) => (
                <Dispatch key={d.id} d={d} {...rest} />
              ))}
            </ul>
          )}
        </>
      )}
    </li>
  );
}

// agentStart is when an agent began the job, its first step's start: the job's own startedAt is when
// its stage started it, before it waited for an agent, so it would count the queue as run time.
const agentStart = (j) => j.dispatches.flatMap((d) => d.steps.map((s) => s.startedAt)).filter(Boolean).sort()[0] ?? null;

// queuedJob: a running job none of whose dispatches an agent has claimed yet shows as queued, not
// spinning, so a job held behind other work does not look like it runs.
const queuedJob = (j) => j.status === 'running' && j.dispatches.length > 0 && j.dispatches.every((d) => d.status === 'queued');

// a dispatch of a job that has several: its own row, then its steps
function Dispatch({ d, picked, open, fold, flip, live }) {
  const key = `dispatch:${d.id}`;
  const here = picked?.dispatchId === d.id;
  const shown = fold(key, here);
  const label = `${HOOKS[d.hook] ?? d.hook}, ${d.agent ?? 'no agent yet'}`;
  return (
    <li>
      <div className="flex items-stretch pl-6">
        <Fold open={shown} label={label} onClick={() => flip(key, here)} />
        <button
          type="button"
          data-row
          className={`${ROW} pl-1.5`}
          aria-current={here && picked.seq == null ? 'true' : undefined}
          onClick={() => (open({ dispatchId: d.id, seq: null }), !shown && flip(key, here))}
        >
          <Status status={d.status === 'canceling' ? 'running' : d.status} result={d.result} />
          <span className="min-w-0 flex-1 truncate" title={label}>
            {label}
          </span>
        </button>
      </div>
      {shown && <Steps d={d} indent={2} picked={picked} open={open} live={live} />}
    </li>
  );
}

// Initialize job, Initialize containers and Finalize job are the agent's own steps, shown muted
function Steps({ d, indent, picked, open, live }) {
  if (d.steps.length === 0) return null;
  const streamed = live?.id === d.id ? live.steps : {};
  return (
    <ol>
      {d.steps.map((s0) => {
        const s = s0.status === 'completed' ? s0 : { ...s0, ...streamed[s0.seq] };
        const muted = s.kind === 'init' || s.kind === 'finalize';
        return (
          <li key={s.seq}>
            <button
              type="button"
              data-row
              className={`${ROW} w-full ${indent === 1 ? 'pl-[44px]' : 'pl-[62px]'} ${muted ? 'text-ink-2' : ''}`}
              aria-current={picked?.dispatchId === d.id && picked.seq === s.seq ? 'true' : undefined}
              onClick={() => open({ dispatchId: d.id, seq: s.seq })}
            >
              <span className={muted ? 'opacity-50 grayscale' : 'contents'}>
                <Status status={s.status} result={s.result} compact />
              </span>
              <span className="min-w-0 flex-1 truncate" title={s.name}>
                {named(s.name)}
              </span>
              {/* a completed record with no reported end has no duration */}
              <span className="text-xs text-ink-2">
                <Duration start={s.status === 'completed' && !s.finishedAt ? null : s.startedAt} end={s.finishedAt} />
              </span>
            </button>
          </li>
        );
      })}
    </ol>
  );
}
