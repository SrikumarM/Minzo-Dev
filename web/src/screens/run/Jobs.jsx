// SPDX-License-Identifier: Apache-2.0
//
// Jobs: the stage, job, dispatch and step tree (docs/web-ui.md section 6), the jobs pane beside
// the log. A step or a dispatch opens its log. A deployment job with VM targets shows one row per
// batch and one cell per target, with its on.failure and on.success dispatches under the target.
// Props: timeline, picked ({dispatchId, seq} shown in the log), onPick({dispatchId, seq}).
import { dispatchGrid, jobName, named } from '../../lib/run.js';
import { Status } from '../../ui/Status.jsx';
import { Duration } from '../../ui/Time.jsx';

const HOOKS = { job: 'Job', lifecycle: 'Lifecycle', on_failure: 'On failure', on_success: 'On success' };

// a row of the tree that opens a log; the open one is barred and tinted
const ROW =
  'flex w-full min-h-0 items-center justify-start gap-2 whitespace-normal rounded-none border-0 border-l-[3px] border-transparent py-[7px] pr-4 text-left text-sm font-normal hover:bg-tint aria-[current=true]:border-ink aria-[current=true]:bg-tint aria-[current=true]:font-semibold max-sm:min-h-11 focus-visible:-outline-offset-2';

export function Jobs({ timeline, picked, onPick }) {
  if (timeline.stages.length === 0) return <p className="px-4 text-ink-2">The run has not started a stage yet.</p>;
  return (
    <ul>
      {timeline.stages.map((s) => (
        <li key={s.id} className="mt-3 first:mt-0">
          <p className="flex items-center gap-2 px-4 pb-1 text-sm font-bold">
            <Status status={s.status} result={s.result} reason={s.waitingReason} compact />
            <span className="[overflow-wrap:anywhere]">{named(s.name)}</span>
          </p>
          <ul>
            {s.jobs.map((j) => {
              const grid = dispatchGrid(j.dispatches);
              return (
                <li key={j.id}>
                  <p className="flex flex-wrap items-center gap-x-2 px-4 pt-1.5 pb-0.5 text-sm">
                    <span className="min-w-0 flex-1 font-semibold [overflow-wrap:anywhere]">{jobName(j)}</span>
                    <Status status={j.status} result={j.result} />
                  </p>
                  {grid ? (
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
                                <p className="px-4 pt-1 text-sm font-semibold [overflow-wrap:anywhere]">{t.resource}</p>
                                <ul>
                                  {t.dispatches.map((d) => (
                                    <Dispatch key={d.id} d={d} picked={picked} onPick={onPick} />
                                  ))}
                                </ul>
                              </li>
                            ))}
                          </ul>
                        </li>
                      ))}
                    </ol>
                  ) : (
                    <ul>
                      {j.dispatches.map((d) => (
                        <Dispatch key={d.id} d={d} picked={picked} onPick={onPick} />
                      ))}
                    </ul>
                  )}
                </li>
              );
            })}
          </ul>
        </li>
      ))}
    </ul>
  );
}

function Dispatch({ d, picked, onPick }) {
  const here = picked?.dispatchId === d.id;
  return (
    <li>
      <button type="button" className={`${ROW} pl-[13px]`} aria-current={here && picked.seq == null ? 'true' : undefined} onClick={() => onPick({ dispatchId: d.id, seq: null })}>
        <Status status={d.status === 'canceling' ? 'running' : d.status} result={d.result} />
        <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
          {HOOKS[d.hook] ?? d.hook}, {d.agent ?? 'no agent yet'}
        </span>
      </button>
      {d.steps.length > 0 && (
        <ol>
          {d.steps.map((s) => (
            <li key={s.seq}>
              <button
                type="button"
                className={`${ROW} pl-[29px]`}
                aria-current={here && picked.seq === s.seq ? 'true' : undefined}
                onClick={() => onPick({ dispatchId: d.id, seq: s.seq })}
              >
                <Status status={s.status} result={s.result} compact />
                <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{named(s.name)}</span>
                {/* a completed record with no reported end has no duration */}
                <span className="text-xs text-ink-2">
                  <Duration start={s.status === 'completed' && !s.finishedAt ? null : s.startedAt} end={s.finishedAt} />
                </span>
              </button>
            </li>
          ))}
        </ol>
      )}
    </li>
  );
}
