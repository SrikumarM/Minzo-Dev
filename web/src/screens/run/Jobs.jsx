// SPDX-License-Identifier: Apache-2.0
//
// Jobs: the stage, job, dispatch and step tree (docs/web-ui.md section 6). A step or a dispatch
// opens its log. A deployment job with VM targets shows one row per batch and one cell per target,
// with its on.failure and on.success dispatches under the target.
// Props: timeline, picked ({dispatchId, seq} shown in the log), onPick({dispatchId, seq}).
import { dispatchGrid, jobName, named } from '../../lib/run.js';
import { Status } from '../../ui/Status.jsx';
import { Duration } from '../../ui/Time.jsx';

const HOOKS = { job: 'Job', lifecycle: 'Lifecycle', on_failure: 'On failure', on_success: 'On success' };

export function Jobs({ timeline, picked, onPick }) {
  if (timeline.stages.length === 0) return <p className="muted">The run has not started a stage yet.</p>;
  return (
    <ul className="tree">
      {timeline.stages.map((s) => (
        <li key={s.id}>
          <p className="tree-row tree-stage">
            <Status status={s.status} result={s.result} reason={s.waitingReason} compact />
            <span>{named(s.name)}</span>
          </p>
          <ul>
            {s.jobs.map((j) => {
              const grid = dispatchGrid(j.dispatches);
              return (
                <li key={j.id}>
                  <p className="tree-row">
                    <Status status={j.status} result={j.result} />
                    <span className="tree-name">{jobName(j)}</span>
                  </p>
                  {grid ? (
                    <ol className="batches">
                      {grid.map((b) => (
                        <li key={b.batchNo}>
                          <p className="meta">
                            Batch {b.batchNo}
                            {b.targets.every((t) => t.dispatches.every((d) => d.result === 'Skipped')) && ', skipped'}
                          </p>
                          <ul className="cells">
                            {b.targets.map((t) => (
                              <li key={t.resource} className="cell">
                                <p className="cell-name">{t.resource}</p>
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
      <button type="button" className="tree-row tree-button" aria-current={here && picked.seq == null ? 'true' : undefined} onClick={() => onPick({ dispatchId: d.id, seq: null })}>
        <Status status={d.status === 'canceling' ? 'running' : d.status} result={d.result} />
        <span className="tree-name">
          {HOOKS[d.hook] ?? d.hook}, {d.agent ?? 'no agent yet'}
        </span>
      </button>
      {d.steps.length > 0 && (
        <ol className="steps">
          {d.steps.map((s) => (
            <li key={s.seq}>
              <button
                type="button"
                className="tree-row tree-button"
                aria-current={here && picked.seq === s.seq ? 'true' : undefined}
                onClick={() => onPick({ dispatchId: d.id, seq: s.seq })}
              >
                <Status status={s.status} result={s.result} compact />
                <span className="tree-name">{named(s.name)}</span>
                {/* a completed record with no reported end has no duration */}
                <Duration start={s.status === 'completed' && !s.finishedAt ? null : s.startedAt} end={s.finishedAt} />
              </button>
            </li>
          ))}
        </ol>
      )}
    </li>
  );
}
