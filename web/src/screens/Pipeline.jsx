// SPDX-License-Identifier: Apache-2.0
//
// Pipeline (plan R63-R70): the back arrow, the name and folder, Run pipeline and Move, then the
// Runs, Stages, Branches and Analytics tabs. Everything polls every 15 s (R74).
// Props: see the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { passRate, runTitle } from '../lib/pipelines.js';
import { named, shortBranch } from '../lib/run.js';
import { projectPath } from '../lib/router.js';
import { span } from '../lib/time.js';
import { useAction, usePoll } from '../hooks.js';
import { SideSheet } from '../ui/Dialog.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { RunRef } from '../ui/RunRef.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { FolderPicker, RunHistory, pipelinesOf } from './Pipelines.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import './delivery.css';

const TABS = [
  { id: 'runs', label: 'Runs' },
  { id: 'stages', label: 'Stages' },
  { id: 'branches', label: 'Branches' },
  { id: 'analytics', label: 'Analytics' },
];

// shortcut: no single-pipeline GET, so the page finds the pipeline in the project's list; read it alone once the API has GET /api/projects/{p}/pipelines/{id} (TD-84)
// shortcut: no Edit action, so connection, branch, YAML path and status name cannot change here; add Edit with the PATCH route (A6) (TD-79)
export default function Pipeline({ project, id, session }) {
  const list = usePoll(() => pipelinesOf(project), 15000, [project, id]);
  const [tab, setTab] = useState('runs');
  const [queueing, setQueueing] = useState(false);
  const [moving, setMoving] = useState(false);
  const p = list.data?.find((x) => x.id === id);
  const base = `/api/projects/${encodeURIComponent(project)}/pipelines/${id}`;
  const actions = p && (
    <>
      {session.can('runs.queue', project) && (
        <button type="button" className="primary" onClick={() => setQueueing(true)}>
          Run pipeline
        </button>
      )}
      {session.can('pipelines.move', project) && (
        <button type="button" onClick={() => setMoving(true)}>
          Move
        </button>
      )}
    </>
  );
  return (
    <>
      <div className="item-head">
        <a className="back" href={projectPath(project, '/pipelines')} aria-label="Back to pipelines">
          <Glyph name="chevron" />
        </a>
        <PageHeader title={p?.name ?? 'Pipeline'} description={p && (p.folder ? `Folder ${p.folder}` : 'No folder')} actions={actions} />
      </div>
      <Panel className="flat" poll={list} empty={() => !p} emptyText={`No pipeline ${id} in ${project}. Pick one from Pipelines.`}>
        {() => (
          <>
            <dl className="facts">
              <div>
                <dt>Repository</dt>
                <dd className="wrap">
                  {p.connection}, {p.repo} on {p.defaultBranch}
                </dd>
              </div>
              <div>
                <dt>YAML path</dt>
                <dd className="wrap">{p.yamlPath}</dd>
              </div>
              <div>
                <dt>Status check</dt>
                <dd>ci/{p.statusName}</dd>
              </div>
            </dl>
            {p.rulesError && <p className="warn facts-warn">The pipeline file on {p.defaultBranch} could not be read: {p.rulesError}</p>}
            <div className="view-tabs">
              <Tabs label="Pipeline history" tabs={TABS} value={tab} onChange={setTab} />
            </div>
            {tab === 'runs' && <RunHistory project={project} pipelineId={id} emptyText={`No run of ${p.name} yet. Run the pipeline to start one.`} />}
            {tab === 'stages' && <Stages base={base} />}
            {tab === 'branches' && <Branches base={base} />}
            {tab === 'analytics' && <Analytics base={base} />}
          </>
        )}
      </Panel>
      {queueing && <QueueDialog project={project} pipeline={p} onClose={() => setQueueing(false)} />}
      {moving && <Move project={project} pipeline={p} pipelines={list.data} onClose={() => setMoving(false)} onMoved={list.reload} />}
    </>
  );
}

// Stages: each stage of the pipeline with the newest of its latest 50 runs that ran it (R68).
function Stages({ base }) {
  const poll = usePoll(() => api(`${base}/stages`), 15000, [base]);
  return (
    <Panel className="flat" poll={poll} empty={(d) => d.items.length === 0} emptyText="No run of this pipeline has a stage yet.">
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
                    <span className="meta block">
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
                <td colSpan={4} className="muted">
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

// Branches: each branch's newest run, newest first, from the server (R69).
function Branches({ base }) {
  const poll = usePoll(() => api(`${base}/branches`), 15000, [base]);
  return (
    <Panel className="flat" poll={poll} empty={(d) => d.items.length === 0} emptyText="No branch of this pipeline has run yet.">
      {(d) => (
        <Table label="Branches" head={['Branch', 'Latest run', 'Requested by', { label: 'Started', num: true }, { label: 'Duration', num: true }]}>
          {d.items.map((r) => (
            <tr key={r.id}>
              <th scope="row">{shortBranch(r.sourceBranch)}</th>
              <td>
                <RunRef run={r} />
              </td>
              <td>{r.requestedBy || <span className="muted">-</span>}</td>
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

const runs = (n) => `${n} ${n === 1 ? 'run' : 'runs'}`;

// Analytics: pass rate and average duration of the latest 50 completed runs, each with the runs it covers (R70).
function Analytics({ base }) {
  const poll = usePoll(() => api(`${base}/analytics`), 15000, [base]);
  return (
    <Panel className="flat" poll={poll}>
      {(a) => (
        <dl className="figures">
          <div>
            <dt>Pass rate</dt>
            <dd className="figure">{passRate(a) ?? '-'}</dd>
            <dd className="meta">{a.completed ? `Of the latest ${runs(a.completed)} completed, counting succeeded with issues` : 'No completed run yet'}</dd>
          </div>
          <div>
            <dt>Average duration</dt>
            <dd className="figure">{a.averageDurationSeconds == null ? '-' : span(a.averageDurationSeconds)}</dd>
            <dd className="meta">{a.durationRuns ? `Over the latest ${runs(a.durationRuns)}` : 'No completed run yet'}</dd>
          </div>
        </dl>
      )}
    </Panel>
  );
}

// Move changes the pipeline's folder, the one pipeline field that can change (R64).
function Move({ project, pipeline, pipelines, onClose, onMoved }) {
  const [folder, setFolder] = useState(pipeline.folder);
  const act = useAction();
  const toast = useToast();
  const submit = async () => {
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/pipelines/${pipeline.id}`, { method: 'PATCH', body: { folder } }));
    if (!res) return;
    toast(folder ? `Moved ${pipeline.name} to ${folder}` : `Moved ${pipeline.name} out of its folder`);
    onMoved();
    onClose();
  };
  return (
    <SideSheet title={`Move ${pipeline.name}`} onClose={onClose} onSubmit={submit} submitLabel="Move pipeline" busy={act.busy} error={act.error}>
      <FolderPicker value={pipeline.folder} onChange={setFolder} pipelines={pipelines} />
    </SideSheet>
  );
}
