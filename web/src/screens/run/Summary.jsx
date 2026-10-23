// SPDX-License-Identifier: Apache-2.0
//
// Summary: a run's errors, repositories (R73), pinned pipeline resources, parameters, artifacts
// and git status (docs/web-ui.md section 6). Props: run (GET /api/runs/{id}), timeline, onOpen(issue): opens an error's log.
import { bytes, errorIssues, shortBranch } from '../../lib/run.js';
import { Table } from '../../ui/Table.jsx';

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
    <div className="summary">
      {(compile.length > 0 || issues.length > 0) && (
        <div className="summary-block wide">
          <h3>Errors</h3>
          <ul className="issues">
            {compile.map((d, i) => (
              <li key={`d${i}`}>
                <span className="mono">{`${d.file}:${d.line}:${d.col}`}</span>
                {'  '}
                {d.message}
              </li>
            ))}
            {issues.map((e, i) =>
              e.dispatchId ? (
                <li key={i}>
                  <button type="button" className="text issue-link" onClick={() => onOpen(e)}>
                    {e.where}: {e.message}
                  </button>
                </li>
              ) : (
                <li key={i}>
                  {e.where}: {e.message}
                </li>
              ),
            )}
          </ul>
        </div>
      )}
      <div className="summary-block">
        <h3>Repositories</h3>
        <dl className="facts">
          {repos.map(([alias, r]) => (
            <div key={alias}>
              <dt>{alias}</dt>
              <dd className="wrap">
                {r.ref ? `${shortBranch(r.ref)} ` : ''}
                <span className="mono" title={r.sha}>
                  {r.sha.slice(0, 7)}
                </span>
              </dd>
            </div>
          ))}
        </dl>
      </div>
      {pipes.length > 0 && (
        <div className="summary-block">
          <h3>Pipeline resources</h3>
          <dl className="facts">
            {pipes.map(([alias, r]) => (
              <div key={alias}>
                <dt>{alias}</dt>
                <dd className="wrap">
                  {r.run ? (
                    <>
                      Pipeline {r.pipeline}, <a href={`/runs/${r.run}`}>run {r.run}</a>
                    </>
                  ) : (
                    <span className="muted">No run pinned</span>
                  )}
                </dd>
              </div>
            ))}
          </dl>
        </div>
      )}
      {params.length > 0 && (
        <div className="summary-block">
          <h3>Parameters</h3>
          <dl className="facts">
            {params.map(([name, v]) => (
              <div key={name}>
                <dt>{name}</dt>
                <dd className="wrap">{value(v)}</dd>
              </div>
            ))}
          </dl>
        </div>
      )}
      {run.artifacts.length > 0 && (
        <div className="summary-block wide">
          <h3>Artifacts</h3>
          <Table label="Artifacts" head={['Name', { label: 'Size', num: true }, 'SHA-256']}>
            {run.artifacts.map((a) => (
              <tr key={a.name}>
                <td>
                  {a.name}
                  {a.pruned && <span className="tag artifact-tag">Pruned</span>}
                </td>
                <td className="num">{bytes(a.size)}</td>
                <td className="mono wrap">{a.sha256}</td>
              </tr>
            ))}
          </Table>
        </div>
      )}
      {run.gitStatus.length > 0 && (
        <div className="summary-block">
          <h3>Git status</h3>
          <ul className="plain">
            {run.gitStatus.map((g, i) => (
              <li key={i} className={g.delivery === 'failed' ? 'error-text' : undefined}>
                {g.name}
                {g.pullRequest ? ` on pull request ${g.pullRequest}` : ''}: {g.state},{' '}
                {g.delivery === 'failed' ? `delivery failed${g.lastError ? `: ${g.lastError}` : ''}` : g.delivery === 'pending' ? 'delivery pending' : 'delivered'}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
