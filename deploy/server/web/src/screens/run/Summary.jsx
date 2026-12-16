// SPDX-License-Identifier: Apache-2.0
//
// Summary parts of the run page (docs/web-ui.md section 6, design 5):
//   <SummaryCard run stages approvals />  who or what started the run, View change and Parameters, when
//     and how long with where that time went, the Repositories and Related ("N published") cells.
//   <Errors run timeline onOpen />  compile diagnostics and error issues; an issue with a step opens its log.
//   <GitStatus run />  the statuses the run reports to the git host.
// The artifacts open in a dialog from "N published". Props: run (GET /api/runs/{id}), timeline,
// onOpen(issue).
import { useState } from 'react';
import { Archive, CalendarClock, Clock } from 'lucide-react';
import { artifactDownloadPath, attemptSpan, bytes, errorIssues, repositoryRows, repositorySummary, shortBranch, when } from '../../lib/run.js';
import { triggerLabel } from '../../lib/pipelines.js';
import { Avatar } from '../../ui/Avatar.jsx';
import { Chip } from '../../ui/Chip.jsx';
import { Dialog } from '../../ui/Dialog.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { Table } from '../../ui/Table.jsx';
import { Duration } from '../../ui/Time.jsx';
import { ChangeDialog } from './Change.jsx';
import { RunParts } from './Times.jsx';

const ROW = 'border-b border-rule px-1.5 py-2.5 text-sm [overflow-wrap:anywhere]';
const LABEL = 'text-base text-ink-2';
const META = 'inline-flex items-center gap-1.5';

const value = (v) => (typeof v === 'string' ? v : JSON.stringify(v));

export function SummaryCard({ run, stages, approvals }) {
  const [dialog, setDialog] = useState(null); // 'change', 'parameters' or 'artifacts'
  const repos = repositorySummary(repositoryRows(run));
  const published = run.artifacts.length;
  const at = run.startedAt ?? run.createdAt;
  return (
    <section aria-label="Run summary" className="rounded-panel border border-rule bg-panel px-5 py-[18px] shadow-card max-sm:px-4">
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <p className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xl font-semibold">
            <span>{triggerLabel(run.reason)}</span>
            {run.requestedFor && (
              <span className="inline-flex items-center gap-2">
                <Avatar name={run.requestedFor} size={26} />
                <span className="[overflow-wrap:anywhere]">{run.requestedFor}</span>
              </span>
            )}
          </p>
          <p className="mt-2.5 flex flex-wrap items-center gap-x-5 gap-y-1.5 text-sm text-ink-2">
            <span className={META}>
              <CalendarClock size={16} strokeWidth={1.5} aria-hidden="true" />
              <span className="sr-only">{run.startedAt ? 'Started' : 'Queued'}</span>
              <span className="text-ink">{when(at)}</span>
            </span>
            {run.startedAt && (
              <span className={META}>
                <Clock size={16} strokeWidth={1.5} aria-hidden="true" />
                <span className="sr-only">Duration</span>
                <b className="font-semibold text-ink">
                  <Duration {...attemptSpan(run)} />
                </b>{' '}
                in total
              </span>
            )}
            <span className={META}>
              <Glyph name="branch" size={15} />
              <b className="font-semibold text-ink [overflow-wrap:anywhere]">{shortBranch(run.sourceBranch)}</b>
              <span className="font-mono text-xs" title={run.sourceSha}>
                {run.sourceSha.slice(0, 7)}
              </span>
            </span>
          </p>
          <RunParts run={run} stages={stages} approvals={approvals} />
        </div>
        <div className="flex flex-wrap gap-2">
          <button type="button" onClick={() => setDialog('change')}>
            View change
          </button>
          <button type="button" onClick={() => setDialog('parameters')}>
            Parameters
          </button>
        </div>
      </div>
      <div className="mt-5 grid gap-x-10 gap-y-4 sm:grid-cols-2">
        <div>
          <p className={`${LABEL} flex items-center gap-2`}>
            Repositories
            <span className="rounded-full bg-tint px-2 text-sm font-semibold text-ink tabular-nums">{repos.count}</span>
          </p>
          <p className="mt-1.5 flex flex-wrap items-center gap-x-1.5 [overflow-wrap:anywhere]">
            <Glyph name="branch" size={15} />
            {repos.names.join(', ') || <span className="text-ink-2">None</span>}
            {repos.more > 0 && <span className="text-ink-2">, +{repos.more}</span>}
          </p>
          <p className="mt-1">
            <a
              href="#resources"
              onClick={(e) => {
                e.preventDefault(); // the hash belongs to the log's deep links (#step=3)
                document.getElementById('resources')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
              }}
            >
              See Resources card for details
            </a>
          </p>
        </div>
        <div>
          <p className={LABEL}>Related</p>
          <p className="mt-1.5">
            {published > 0 ? (
              <button type="button" className="text inline-flex items-center gap-1.5 font-normal no-underline hover:underline" onClick={() => setDialog('artifacts')}>
                <Archive size={15} strokeWidth={1.5} aria-hidden="true" />
                {published} published
              </button>
            ) : (
              <span className="inline-flex items-center gap-1.5 text-ink-2">
                <Archive size={15} strokeWidth={1.5} aria-hidden="true" />
                Nothing published
              </span>
            )}
            {run.artifacts.some((a) => a.warning) && (
              <span className="ml-2 align-middle">
                <Chip lamp="issues">Old agent</Chip>
              </span>
            )}
          </p>
        </div>
      </div>
      {dialog === 'change' && <ChangeDialog runId={run.id} onClose={() => setDialog(null)} />}
      {dialog === 'parameters' && <ParametersDialog run={run} onClose={() => setDialog(null)} />}
      {dialog === 'artifacts' && <ArtifactsDialog run={run} onClose={() => setDialog(null)} />}
    </section>
  );
}

// ParametersDialog lists what the run was queued with. Queue-time variables are never returned (KTD13).
function ParametersDialog({ run, onClose }) {
  const params = Object.entries(run.parameters ?? {});
  return (
    <Dialog title="Parameters" onClose={onClose}>
      {params.length === 0 ? (
        <p className="text-ink-2">This run was queued without parameters.</p>
      ) : (
        <dl className="grid grid-cols-[minmax(0,180px)_minmax(0,1fr)] border-t border-rule max-sm:grid-cols-[110px_minmax(0,1fr)]">
          {params.map(([name, v]) => (
            <div key={name} className="contents">
              <dt className="border-b border-rule px-1.5 py-2.5 font-semibold text-ink-2 [overflow-wrap:anywhere]">{name}</dt>
              <dd className="border-b border-rule px-1.5 py-2.5 [overflow-wrap:anywhere]">{value(v)}</dd>
            </div>
          ))}
        </dl>
      )}
    </Dialog>
  );
}

// Download is a link to the route that redirects to a presigned URL of the bucket, so the browser
// fetches the bytes from the bucket and the server moves none. The route needs runs.view, which
// opening the run already took; a pruned artifact has nothing to download.
function ArtifactsDialog({ run, onClose }) {
  return (
    <Dialog title="Published artifacts" size="lg" onClose={onClose}>
      <Table label="Artifacts" head={['Name', 'Stage', { label: 'Size', num: true }, 'SHA-256', '']}>
        {run.artifacts.map((a) => (
          <tr key={`${a.name}${a.attempt}`}>
            <td>
              <span className="inline-flex flex-wrap items-center gap-2">
                {a.name}
                {a.pruned && <Chip lamp="disabled">Pruned</Chip>}
              </span>
              {a.warning && <p className="mt-1 max-w-prose text-xs text-warn">{a.warning}</p>}
            </td>
            <td>{a.stage || '-'}</td>
            <td className="num">{bytes(a.size)}</td>
            <td className="font-mono text-xs break-all">{a.sha256}</td>
            <td className="w-px text-right">
              {!a.pruned && (
                <a className="button" href={artifactDownloadPath(run.id, a.name)} aria-label={`Download ${a.name}`}>
                  Download
                </a>
              )}
            </td>
          </tr>
        ))}
      </Table>
    </Dialog>
  );
}

export function Errors({ run, timeline, onOpen }) {
  const compile = (run.diagnostics ?? []).filter((d) => d.severity === 'error');
  const issues = errorIssues(timeline);
  if (compile.length === 0 && issues.length === 0) return null;
  return (
    <section className="mt-5 rounded-panel border border-rule bg-panel px-5 py-4 shadow-card max-sm:px-4" aria-labelledby="run-errors">
      <h2 id="run-errors" className="mb-2 text-lg font-bold font-stretch-[112%]">
        Errors
      </h2>
      <ul className="border-t border-rule">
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
  );
}

export function GitStatus({ run }) {
  if (run.gitStatus.length === 0) return null;
  return (
    <section className="mt-5 rounded-panel border border-rule bg-panel px-5 py-4 shadow-card max-sm:px-4" aria-labelledby="run-git-status">
      <h2 id="run-git-status" className="mb-2 text-lg font-bold font-stretch-[112%]">
        Git status
      </h2>
      <ul className="border-t border-rule">
        {run.gitStatus.map((g, i) => (
          <li key={i} className={g.delivery === 'failed' ? `${ROW} text-bad` : ROW}>
            {g.name}
            {g.pullRequest ? ` on pull request ${g.pullRequest}` : ''}: {g.state},{' '}
            {g.delivery === 'failed' ? `delivery failed${g.lastError ? `: ${g.lastError}` : ''}` : g.delivery === 'pending' ? 'delivery pending' : 'delivered'}
          </li>
        ))}
      </ul>
    </section>
  );
}
