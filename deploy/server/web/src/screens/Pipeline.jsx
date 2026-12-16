// SPDX-License-Identifier: Apache-2.0
//
// Pipeline (plan R63-R70, M14e design 4): the back arrow, the name and folder, Edit (the YAML editor,
// screens/PipelineEdit.jsx), Run pipeline and a menu (Star, Move to folder, Disable or Resume, Delete),
// then the Runs, Stages and Branches tabs in cards. The "!" beside the name opens the repository
// details. The Graph and Analytics tabs are turned off: their code is commented out here. A disabled
// pipeline shows a Disabled badge and its Run pipeline button is disabled.
// Everything polls every 15 s (R74).
// Props: see the route table in app.jsx.
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { runTitle } from '../lib/pipelines.js';
import { named, shortBranch } from '../lib/run.js';
import { projectPath } from '../lib/router.js';
import { navigate, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { H1 } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Popover } from '../ui/Popover.jsx';
import { RunRef } from '../ui/RunRef.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { DeletePipeline, Move, PAUSED, RunHistory, pipelinesOf, useStars } from './Pipelines.jsx';
import { QueueDialog } from './QueueDialog.jsx';
// import { PipelineGraph } from './run/Graph.jsx'; // with the Graph tab: also anchorHash of lib/logs.js
// with the Analytics tab: passRate of lib/pipelines.js and span of lib/time.js

const TABS = [
  { id: 'runs', label: 'Runs' },
  { id: 'stages', label: 'Stages' },
  // { id: 'graph', label: 'Graph' },
  { id: 'branches', label: 'Branches' },
  // { id: 'analytics', label: 'Analytics' },
];

// shortcut: no single-pipeline GET, so the page finds the pipeline in the project's list; read it alone once the API has GET /api/projects/{p}/pipelines/{id} (TD-84)
// shortcut: the editor's Settings change only the name, YAML path and default branch; connection, repository and status name need a new pipeline (TD-79)
export default function Pipeline({ project, id, session }) {
  const list = usePoll(() => pipelinesOf(project), 15000, [project, id]);
  const [tab, setTab] = useState('runs');
  const [queueing, setQueueing] = useState(false);
  const [moving, setMoving] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [disabling, setDisabling] = useState(false);
  const toast = useToast();
  const stars = useStars(project, list.data);
  const p = list.data?.find((x) => x.id === id);
  const base = `/api/projects/${encodeURIComponent(project)}/pipelines/${id}`;
  const resume = async () => {
    try {
      await api(`${base}/resume`, { method: 'POST' });
      toast(`Pipeline ${p.name} resumed. Triggers it missed while disabled are not replayed.`);
      list.reload();
    } catch (e) {
      toast(e.message);
    }
  };
  const actions = p && (
    <>
      {session.can('pipelines.edit', project) && (
        <button type="button" onClick={() => navigate(projectPath(project, `/pipelines/${id}/edit`))}>
          Edit
        </button>
      )}
      {session.can('runs.queue', project) && (
        <button
          type="button"
          className="primary"
          disabled={!p.enabled}
          title={p.enabled ? undefined : PAUSED}
          onClick={() => setQueueing(true)}
        >
          Run pipeline
        </button>
      )}
      <OverflowMenu
        label={`More actions for pipeline ${p.name}`}
        items={[
          { label: stars.isFav(p) ? 'Unstar' : 'Star', onSelect: () => stars.toggle(p) },
          session.can('pipelines.move', project) && { label: 'Move to folder', onSelect: () => setMoving(true) },
          session.can('pipelines.edit', project) && (p.enabled ? { label: 'Disable', onSelect: () => setDisabling(true) } : { label: 'Resume', onSelect: resume }),
          session.can('pipelines.delete', project) && { label: 'Delete', danger: true, onSelect: () => setRemoving(true) },
        ].filter(Boolean)}
      />
    </>
  );
  return (
    <>
      <header className="mb-[22px] flex flex-wrap items-center gap-3.5">
        <a className="grid size-[38px] shrink-0 place-items-center rounded-full text-ink no-underline hover:bg-tint" href={projectPath(project, '/pipelines')} aria-label="Back to pipelines">
          <Glyph name="back" size={20} />
        </a>
        <div className="min-w-0 flex-[1_1_320px]">
          <div className="flex items-center gap-1.5">
            <h1 className={`${H1} break-words`}>
              {p?.name ?? 'Pipeline'}
              {p && !p.enabled && (
                <span className="ml-3 align-middle">
                  <Chip lamp="disabled">Disabled</Chip>
                </span>
              )}
            </h1>
            {p && <Source pipeline={p} />}
          </div>
          {p && <p className="mt-1.5 text-sm text-ink-2">{p.folder ? `Folder ${p.folder}` : 'No folder'}</p>}
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </header>
      <Panel poll={list} empty={() => !p} emptyText={`No pipeline ${id} in ${project}. Pick one from Pipelines.`}>
        {() => (
          <>
            {p.rulesError && (
              <p className="mb-[18px] rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">
                The pipeline file on {p.defaultBranch} could not be read: {p.rulesError}
              </p>
            )}
            <Tabs label="Pipeline history" tabs={TABS} value={tab} onChange={setTab} />
            {tab === 'runs' && <RunHistory project={project} pipelineId={id} session={session} toggle fields={['state', 'requestedFor', 'branch']} emptyText={`No run of ${p.name} yet. Run the pipeline to start one.`} />}
            {tab === 'stages' && <Stages base={base} />}
            {/* {tab === 'graph' && <Graph project={project} pipelineId={id} />} */}
            {tab === 'branches' && <Branches base={base} />}
            {/* {tab === 'analytics' && <Analytics base={base} />} */}
          </>
        )}
      </Panel>
      {queueing && <QueueDialog project={project} pipeline={p} onClose={() => setQueueing(false)} />}
      {moving && <Move project={project} pipeline={p} pipelines={list.data} onClose={() => setMoving(false)} onMoved={list.reload} />}
      {disabling && (
        <Confirm
          title={`Disable pipeline ${p.name}?`}
          label="Disable pipeline"
          method="POST"
          path={`${base}/disable`}
          text="While it is disabled, its triggers (pushes, pull requests, schedules, pipeline completions) are ignored and no run can be queued. Runs already queued or running go on. Resume does not replay the triggers it missed."
          onClose={(done) => {
            setDisabling(false);
            if (!done) return;
            toast(`Pipeline ${p.name} disabled`);
            list.reload();
          }}
        />
      )}
      {removing && (
        <DeletePipeline
          project={project}
          pipeline={p}
          onClose={(done) => {
            setRemoving(false);
            if (done) navigate(projectPath(project, '/pipelines'));
          }}
        />
      )}
    </>
  );
}

// Source: the "!" beside the name. It opens where the pipeline's YAML comes from: the repository, its
// connection and what the runs report to the git host.
function Source({ pipeline: p }) {
  const btn = useRef(null);
  const [open, setOpen] = useState(false);
  const rows = [
    ['Repository', p.repo],
    ['Default branch', p.defaultBranch],
    ['Connection', p.connection],
    ['YAML path', p.yamlPath],
    ['Status check', `minzo/${p.statusName}`],
  ];
  return (
    <>
      <button ref={btn} type="button" className="icon shrink-0 text-ink-2" aria-label="Repository and connection" title="Repository and connection" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Glyph name="alert" size={18} />
      </button>
      <Popover open={open} anchor={btn} onClose={() => setOpen(false)} limit={320} role="dialog" aria-label="Repository and connection" className="max-w-md px-4 py-3">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-5 gap-y-2 text-sm font-normal tracking-normal">
          {rows.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-ink-2">{label}</dt>
              <dd className="font-semibold [overflow-wrap:anywhere]">{value}</dd>
            </div>
          ))}
        </dl>
      </Popover>
    </>
  );
}

// Stages: each stage of the pipeline with the newest of its latest 50 runs that ran it (R68).
function Stages({ base }) {
  const poll = usePoll(() => api(`${base}/stages`), 15000, [base]);
  return (
    <Panel poll={poll} empty={(d) => d.items.length === 0} emptyText="No run of this pipeline has a stage yet.">
      {(d) => (
        <Table label="Stages" head={['Stage', 'Latest result', 'Run', 'Started', { label: 'Elapsed', num: true }]}>
          {d.items.map((s) => (
            <tr key={s.name}>
              <th scope="row">{named(s.name)}</th>
              {s.run ? (
                <>
                  <td>
                    <Status status={s.status} result={s.result} />
                  </td>
                  <td>
                    <a href={`/runs/${s.run.id}`}>{runTitle(s.run)}</a>
                    <span className="block text-[12.5px] text-ink-2">
                      {s.run.requestedBy ? `${s.run.requestedBy}, ` : ''}
                      {shortBranch(s.run.sourceBranch)}
                    </span>
                  </td>
                  <td>
                    <Time iso={s.startedAt} />
                  </td>
                  <td className="num">
                    <Duration start={s.startedAt} end={s.finishedAt} />
                  </td>
                </>
              ) : (
                <td colSpan={4} className="text-ink-2">
                  Not run in the last 50 runs
                </td>
              )}
            </tr>
          ))}
        </Table>
      )}
    </Panel>
  );
}

// Turned off, kept to bring back with the Graph tab:
// // Graph: the stages and jobs of the pipeline's latest run joined by their dependsOn, with the run's
// // live status; a job opens its log on the run page. A pipeline that never ran has no plan to draw.
// // shortcut: the graph is the latest run's plan, not the YAML on the default branch, so an edit shows after the next run; compile a preview when that matters (TD-266)
// function Graph({ project, pipelineId }) {
//   const poll = usePoll(
//     async () => {
//       const list = await api(`/api/runs?project=${encodeURIComponent(project)}&pipelineId=${pipelineId}&limit=1`);
//       const latest = list.items[0];
//       if (!latest) return null;
//       const run = await api(`/api/runs/${latest.id}`);
//       return { latest, plan: run.plan, timeline: await api(`/api/runs/${latest.id}/timeline`) };
//     },
//     15000,
//     [project, pipelineId],
//   );
//   return (
//     <Panel poll={poll} empty={(d) => !d?.plan} emptyText="No run of this pipeline has a plan to draw yet. Run the pipeline to see its stages and jobs.">
//       {(d) => (
//         <>
//           <p className="mb-3 flex flex-wrap items-center gap-x-2 text-sm text-ink-2">
//             <span>The plan of the latest run. Select a job to open its log.</span>
//             <RunRef run={d.latest} />
//           </p>
//           <PipelineGraph plan={d.plan} timeline={d.timeline} onJob={({ dispatchId, seq }) => navigate(`/runs/${d.latest.id}${anchorHash({ step: seq ?? 1, dispatch: dispatchId })}`)} />
//         </>
//       )}
//     </Panel>
//   );
// }

// Branches: each branch's newest run, newest first, from the server (R69).
function Branches({ base }) {
  const poll = usePoll(() => api(`${base}/branches`), 15000, [base]);
  return (
    <Panel poll={poll} empty={(d) => d.items.length === 0} emptyText="No branch of this pipeline has run yet.">
      {(d) => (
        <Table label="Branches" head={['Branch', 'Latest run', 'Requested by', { label: 'Started', num: true }, { label: 'Duration', num: true }]}>
          {d.items.map((r) => (
            <tr key={r.id}>
              <th scope="row">{shortBranch(r.sourceBranch)}</th>
              <td>
                <RunRef run={r} />
              </td>
              <td>{r.requestedBy || <span className="text-ink-2">-</span>}</td>
              <td className="num">
                <Time iso={r.startedAt ?? r.createdAt} />
              </td>
              <td className="num">
                <Duration start={r.startedAt} end={r.finishedAt} />
              </td>
            </tr>
          ))}
        </Table>
      )}
    </Panel>
  );
}

// Turned off, kept to bring back with the Analytics tab and its API route (internal/server/api/pipelines.go):
// const FIGURE = 'mt-1 text-[34px] leading-tight font-extrabold tabular-nums font-stretch-[112%]';
// const runs = (n) => `${n} ${n === 1 ? 'run' : 'runs'}`;
//
// // Analytics: pass rate and average duration of the latest 50 completed runs, each with the runs it covers (R70).
// function Analytics({ base }) {
//   const poll = usePoll(() => api(`${base}/analytics`), 15000, [base]);
//   return (
//     <Panel poll={poll}>
//       {(a) => (
//         <dl className="grid gap-x-11 sm:grid-cols-2">
//           <div className="border-b border-rule px-1.5 py-4">
//             <dt className="font-semibold text-ink-2">Pass rate</dt>
//             <dd className={FIGURE}>{passRate(a) ?? '-'}</dd>
//             <dd className="mt-1.5 text-sm text-ink-2">{a.completed ? `Of the latest ${runs(a.completed)} completed, counting succeeded with issues` : 'No completed run yet'}</dd>
//           </div>
//           <div className="border-b border-rule px-1.5 py-4">
//             <dt className="font-semibold text-ink-2">Average duration</dt>
//             <dd className={FIGURE}>{a.averageDurationSeconds == null ? '-' : span(a.averageDurationSeconds)}</dd>
//             <dd className="mt-1.5 text-sm text-ink-2">{a.durationRuns ? `Over the latest ${runs(a.durationRuns)}` : 'No completed run yet'}</dd>
//           </div>
//         </dl>
//       )}
//     </Panel>
//   );
// }
