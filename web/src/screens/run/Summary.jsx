// SPDX-License-Identifier: Apache-2.0
//
// Summary: a run's errors, repositories (R73), pinned pipeline resources, parameters, artifacts
// and git status (docs/web-ui.md section 6). Props: run (GET /api/runs/{id}), timeline, onOpen(issue): opens an error's log.
import { Fragment } from 'react';
import { bytes, errorIssues, shortBranch } from '../../lib/run.js';
import { Chip } from '../../ui/Chip.jsx';
import { H3 } from '../../ui/Panel.jsx';
import { Table } from '../../ui/Table.jsx';

const ROW = 'border-b border-rule px-1.5 py-2.5 text-sm [overflow-wrap:anywhere]';
const DL = 'grid grid-cols-[180px_minmax(0,1fr)] border-t-2 border-ink max-sm:grid-cols-[120px_minmax(0,1fr)]';
const DT = 'border-b border-rule px-1.5 py-2.5 font-semibold text-ink-2 [overflow-wrap:anywhere]';
const DD = 'border-b border-rule px-1.5 py-2.5 [overflow-wrap:anywhere]';

const value = (v) => (typeof v === 'string' ? v : JSON.stringify(v));

// shortcut: no artifact download from the browser, so artifacts list name, size and SHA-256 only; add Download once the REST route exists (A7) (TD-80)
export function Summary({ run, timeline, onOpen }) {
  const compile = (run.diagnostics ?? []).filter((d) => d.severity === 'error');
  const issues = errorIssues(timeline);
  const resources = Object.entries(run.resources ?? {});
  // R73: each repository resource, self (the run's own) among them, with its ref and commit.
  const repos = resources.filter(([, r]) => r.sha);
  const pipes = resources.filter(([, r]) => !r.sha);
  const params = Object.entries(run.parameters ?? {});
  return (
    <div className="grid items-start gap-x-11 gap-y-[34px] lg:grid-cols-2">
      {(compile.length > 0 || issues.length > 0) && (
        <section className="lg:col-span-2">
          <h3 className={H3}>Errors</h3>
          <ul className="border-t-2 border-ink">
            {compile.map((d, i) => (
              <li key={`d${i}`} className={`${ROW} text-bad`}>
                <span className="font-mono text-xs">{`${d.file}:${d.line}:${d.col}`}</span>
                {'  '}
                {d.message}
              </li>
            ))}
            {issues.map((e, i) =>
              e.dispatchId ? (
                <li key={i} className={ROW}>
                  <button type="button" className="text text-left font-normal whitespace-normal text-bad" onClick={() => onOpen(e)}>
                    {e.where}: {e.message}
                  </button>
                </li>
              ) : (
                <li key={i} className={`${ROW} text-bad`}>
                  {e.where}: {e.message}
                </li>
              ),
            )}
          </ul>
        </section>
      )}
      <section>
        <h3 className={H3}>Repositories</h3>
        <dl className={DL}>
          {repos.map(([alias, r]) => (
            <Fragment key={alias}>
              <dt className={DT}>{alias}</dt>
              <dd className={DD}>
                {r.ref ? `${shortBranch(r.ref)} ` : ''}
                <span className="font-mono text-xs" title={r.sha}>
                  {r.sha.slice(0, 7)}
                </span>
              </dd>
            </Fragment>
          ))}
        </dl>
      </section>
      {pipes.length > 0 && (
        <section>
          <h3 className={H3}>Pipeline resources</h3>
          <dl className={DL}>
            {pipes.map(([alias, r]) => (
              <Fragment key={alias}>
                <dt className={DT}>{alias}</dt>
                <dd className={DD}>
                  {r.run ? (
                    <>
                      Pipeline {r.pipeline}, <a href={`/runs/${r.run}`}>run {r.run}</a>
                    </>
                  ) : (
                    <span className="text-ink-2">No run pinned</span>
                  )}
                </dd>
              </Fragment>
            ))}
          </dl>
        </section>
      )}
      {params.length > 0 && (
        <section>
          <h3 className={H3}>Parameters</h3>
          <dl className={DL}>
            {params.map(([name, v]) => (
              <Fragment key={name}>
                <dt className={DT}>{name}</dt>
                <dd className={DD}>{value(v)}</dd>
              </Fragment>
            ))}
          </dl>
        </section>
      )}
      {run.artifacts.length > 0 && (
        <section className="lg:col-span-2">
          <h3 className={H3}>Artifacts</h3>
          <Table label="Artifacts" head={['Name', { label: 'Size', num: true }, 'SHA-256']}>
            {run.artifacts.map((a) => (
              <tr key={a.name}>
                <td>
                  <span className="inline-flex flex-wrap items-center gap-2">
                    {a.name}
                    {a.pruned && <Chip lamp="disabled">Pruned</Chip>}
                  </span>
                </td>
                <td className="num">{bytes(a.size)}</td>
                <td className="font-mono text-xs break-all">{a.sha256}</td>
              </tr>
            ))}
          </Table>
        </section>
      )}
      {run.gitStatus.length > 0 && (
        <section>
          <h3 className={H3}>Git status</h3>
          <ul className="border-t-2 border-ink">
            {run.gitStatus.map((g, i) => (
              <li key={i} className={g.delivery === 'failed' ? `${ROW} text-bad` : ROW}>
                {g.name}
                {g.pullRequest ? ` on pull request ${g.pullRequest}` : ''}: {g.state},{' '}
                {g.delivery === 'failed' ? `delivery failed${g.lastError ? `: ${g.lastError}` : ''}` : g.delivery === 'pending' ? 'delivery pending' : 'delivered'}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}
