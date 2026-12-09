// SPDX-License-Identifier: Apache-2.0
//
// Tests tab of the run page (docs/web-ui.md section 6, Tests): the totals of every test run the
// run's jobs published, the test runs with their failed cases behind a disclosure, and the
// coverage summaries. Reads GET /api/runs/{id}/tests every 3 s until the run is final, and one
// test run's failed cases from GET /api/runs/{id}/tests/{testRunId} when its row opens.
// Props: run (GET /api/runs/{id}).
import { useState } from 'react';
import { api } from '../../lib/api.js';
import { failedFirst, ms, passRate, percent, resultJob, testTotals } from '../../lib/tests.js';
import { usePoll } from '../../hooks.js';
import { Chip } from '../../ui/Chip.jsx';
import { H2, Panel } from '../../ui/Panel.jsx';
import { Table } from '../../ui/Table.jsx';

const n = (v) => v.toLocaleString('en-GB');
const SECTION = 'mt-5 rounded-panel border border-rule bg-panel px-5 py-4 shadow-card max-sm:px-4';

export function Tests({ run }) {
  const done = run.status === 'completed';
  const poll = usePoll(() => api(`/api/runs/${run.id}/tests`), done ? 0 : 3000, [run.id, done]);
  return (
    <Panel
      plain
      poll={poll}
      empty={(d) => d.testRuns.length === 0 && d.coverage.length === 0}
      emptyText={
        done
          ? 'No step of this run published test results or coverage. TestResultsPublish@1, CoveragePublish@1 and TestPlatformRun@1 publish them here.'
          : 'No test results yet. They show here as the steps that publish them finish.'
      }
    >
      {(d) => (
        <>
          {d.testRuns.length > 0 && <Summary runs={d.testRuns} />}
          {d.truncated && <p className="mt-3 text-sm text-ink-2">This run holds more results than the page lists; the first 1,000 test runs and coverage summaries are shown.</p>}
          {d.testRuns.length > 0 && <TestRuns runId={run.id} runs={failedFirst(d.testRuns)} />}
          {d.coverage.length > 0 && <Coverage items={d.coverage} />}
        </>
      )}
    </Panel>
  );
}

function Summary({ runs }) {
  const t = testTotals(runs);
  const cells = [
    ['Total tests', n(t.total), ''],
    ['Passed', n(t.passed), 'text-ok'],
    ['Failed', n(t.failed), t.failed ? 'text-bad' : ''],
    ['Skipped', n(t.skipped), ''],
    ['Pass rate', passRate(t), ''],
    ['Run time', ms(t.durationMs), ''],
  ];
  return (
    <section aria-label="Test summary" className="rounded-panel border border-rule bg-panel px-5 py-[18px] shadow-card max-sm:px-4">
      <dl className="grid grid-cols-[repeat(auto-fit,minmax(110px,1fr))] gap-x-6 gap-y-3">
        {cells.map(([label, value, tone]) => (
          <div key={label}>
            <dt className="text-sm text-ink-2">{label}</dt>
            <dd className={`mt-1 text-2xl font-semibold tabular-nums ${tone}`}>{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

function TestRuns({ runId, runs }) {
  const [open, setOpen] = useState({}); // test run id: shown
  return (
    <section className={SECTION} aria-labelledby="run-test-runs">
      <h2 id="run-test-runs" className={`${H2} mb-2`}>
        Test runs <span className="ml-1 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{runs.length}</span>
      </h2>
      <Table
        label="Test run results"
        head={['Test run', 'Job', { label: 'Passed', num: true }, { label: 'Failed', num: true }, { label: 'Skipped', num: true }, { label: 'Duration', num: true }]}
      >
        {runs.map((r) => (
          <TestRunRows key={r.id} runId={runId} r={r} open={!!open[r.id]} onToggle={() => setOpen((o) => ({ ...o, [r.id]: !o[r.id] }))} />
        ))}
      </Table>
    </section>
  );
}

function TestRunRows({ runId, r, open, onToggle }) {
  const tags = [r.format, r.platform, r.configuration].filter(Boolean).join(' · ');
  return (
    <>
      <tr>
        <td className="[overflow-wrap:anywhere]">
          <span className="inline-flex flex-wrap items-center gap-2">
            <Chip lamp={r.failed ? 'failed' : 'succeeded'}>{r.failed ? 'Failed' : 'Passed'}</Chip>
            <b className="font-semibold">{r.title}</b>
          </span>
          <span className="mt-0.5 block text-xs text-ink-2">
            {tags}
            {r.artifact && <> · files in artifact {r.artifact}</>}
          </span>
          {r.failed > 0 && (
            <button type="button" className="text mt-1 text-sm" aria-expanded={open} aria-controls={`failures-${r.id}`} onClick={onToggle}>
              {open ? 'Hide failed tests' : `Show ${r.failed === 1 ? 'the failed test' : `${n(r.failed)} failed tests`}`}
            </button>
          )}
        </td>
        <td className="[overflow-wrap:anywhere]">{resultJob(r)}</td>
        <td className="num">{n(r.passed)}</td>
        <td className={`num ${r.failed ? 'font-semibold text-bad' : ''}`}>{n(r.failed)}</td>
        <td className="num">{n(r.skipped)}</td>
        <td className="num whitespace-nowrap">{ms(r.durationMs)}</td>
      </tr>
      {open && (
        <tr id={`failures-${r.id}`}>
          <td colSpan={6}>
            <Failures runId={runId} r={r} />
          </td>
        </tr>
      )}
    </>
  );
}

// Failures lists one test run's kept failed cases; each opens to its message and stack trace.
function Failures({ runId, r }) {
  const poll = usePoll(() => api(`/api/runs/${runId}/tests/${r.id}`).then((d) => d.failures), 0, [runId, r.id]);
  return (
    <Panel poll={poll} empty={(f) => f.length === 0} emptyText="The failed cases of this test run were not kept.">
      {(f) => (
        <>
          {r.failed > f.length && (
            <p className="mb-2 text-sm text-ink-2">
              Showing the first {n(f.length)} of {n(r.failed)} failed tests.
            </p>
          )}
          <ul aria-label={`Failed tests of ${r.title}`} className="border-t border-rule">
            {f.map((c, i) => (
              <li key={i} className="border-b border-rule">
                <details>
                  <summary className="cursor-pointer px-1.5 py-2 [overflow-wrap:anywhere]">
                    <b className="font-semibold text-bad">{c.name}</b>
                    {c.class && <span className="ml-2 text-xs text-ink-2">{c.class}</span>}
                    {c.durationMs > 0 && <span className="ml-2 text-xs text-ink-2 tabular-nums">{ms(c.durationMs)}</span>}
                  </summary>
                  <div className="px-1.5 pb-3">
                    {c.message ? (
                      <pre className="font-mono text-code leading-5 whitespace-pre-wrap [overflow-wrap:anywhere]">{c.message}</pre>
                    ) : (
                      <p className="text-sm text-ink-2">No message.</p>
                    )}
                    {c.stack && (
                      <>
                        <h3 className="mt-3 mb-1 text-xs font-semibold text-ink-2">Stack trace</h3>
                        <pre className="max-h-80 overflow-auto rounded-ctl bg-tint px-3 py-2 font-mono text-[length:calc(12px*var(--ui-scale))] leading-5">{c.stack}</pre>
                      </>
                    )}
                  </div>
                </details>
              </li>
            ))}
          </ul>
        </>
      )}
    </Panel>
  );
}

function Coverage({ items }) {
  return (
    <section className={SECTION} aria-labelledby="run-coverage">
      <h2 id="run-coverage" className={`${H2} mb-2`}>
        Code coverage
      </h2>
      <Table label="Coverage by job" head={['Job', 'Format', { label: 'Lines', num: true }, { label: 'Branches', num: true }, 'Reports']}>
        {items.map((c) => (
          <tr key={c.id}>
            <td className="[overflow-wrap:anywhere]">{resultJob(c)}</td>
            <td>{c.format}</td>
            <td className="num whitespace-nowrap">
              <b className="font-semibold">{percent(c.linesCovered, c.linesTotal)}</b>
              <span className="block text-xs text-ink-2">
                {n(c.linesCovered)} of {n(c.linesTotal)}
              </span>
            </td>
            <td className="num whitespace-nowrap">
              <b className="font-semibold">{percent(c.branchesCovered, c.branchesTotal)}</b>
              <span className="block text-xs text-ink-2">
                {n(c.branchesCovered)} of {n(c.branchesTotal)}
              </span>
            </td>
            <td className="text-sm [overflow-wrap:anywhere]">{c.artifact ? `${c.files} in artifact ${c.artifact}` : `${c.files}`}</td>
          </tr>
        ))}
      </Table>
    </section>
  );
}
