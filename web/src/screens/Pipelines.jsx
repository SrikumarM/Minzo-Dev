// SPDX-License-Identifier: Apache-2.0
//
// Pipelines (docs/web-ui.md section 5): the Pipelines tab (each pipeline with its last run, sorted
// and filtered in the browser over every page) and the Runs tab (the project's runs, newest first).
// RunHistory is also the pipeline page's run history. Props: see the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { GIT_KINDS } from '../lib/admin.js';
import { allPages } from '../lib/dashboard.js';
import { projectPath } from '../lib/router.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { RunRef } from '../ui/RunRef.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { QueueDialog } from './QueueDialog.jsx';

const TABS = [
  { id: 'pipelines', label: 'Pipelines' },
  { id: 'runs', label: 'Runs' },
];

export default function Pipelines({ project, query, session }) {
  const [tab, setTab] = useState(query.get('tab') === 'runs' ? 'runs' : 'pipelines');
  const list = usePoll(() => allPages(api, `/api/projects/${encodeURIComponent(project)}/pipelines`), 15000, [project]);
  return (
    <>
      <h1>Pipelines</h1>
      <div className="sheet">
        <div className="sheet-tabs">
          <Tabs label="Pipelines and runs" tabs={TABS} value={tab} onChange={setTab} />
        </div>
        {tab === 'pipelines' ? <PipelineList project={project} list={list} session={session} /> : <ProjectRuns project={project} list={list} session={session} />}
      </div>
    </>
  );
}

const lastAt = (p) => (p.lastRun ? Date.parse(p.lastRun.createdAt) : -Infinity);
const SORTS = {
  last: (a, b) => lastAt(b) - lastAt(a) || a.name.localeCompare(b.name),
  name: (a, b) => a.name.localeCompare(b.name),
};

function PipelineList({ project, list, session }) {
  const [filter, setFilter] = useState('');
  const [sort, setSort] = useState('last');
  const [adding, setAdding] = useState(false);
  const add = session.can('pipelines.manage', project) && (
    <button type="button" onClick={() => setAdding(true)}>
      New pipeline
    </button>
  );
  const f = filter.trim().toLowerCase();
  const shown = (d) => d.filter((p) => p.name.toLowerCase().includes(f) || p.repo.toLowerCase().includes(f)).sort(SORTS[sort]);
  const bar = (
    <div className="filters">
      <label className="inline-field">
        Filter
        <input type="search" placeholder="Name or repository" value={filter} onChange={(e) => setFilter(e.target.value)} />
      </label>
      <label className="inline-field">
        Sort by
        <select value={sort} onChange={(e) => setSort(e.target.value)}>
          <option value="last">Last run</option>
          <option value="name">Name</option>
        </select>
      </label>
      {add}
    </div>
  );
  return (
    <>
      <Panel actions={bar} poll={list} empty={(d) => d.length === 0} emptyText={`No pipelines in ${project} yet.`} emptyAction={add}>
        {(d) =>
          shown(d).length === 0 ? (
            <p className="panel-state muted">No pipeline name or repository contains “{filter.trim()}”.</p>
          ) : (
            <div className="wide">
            <Table label="Pipelines" head={['Name', 'Repository', 'Last run', 'When', { label: 'Duration', num: true }]}>
              {shown(d).map((p) => (
                <tr key={p.id}>
                  <td>
                    <a className="pipe-link" href={projectPath(project, `/pipelines/${p.id}`)}>
                      {p.name}
                    </a>
                  </td>
                  <td>{p.repo}</td>
                  <td>{p.lastRun ? <RunRef run={p.lastRun} /> : <span className="muted">No run yet</span>}</td>
                  <td>
                    <Time iso={p.lastRun?.startedAt ?? p.lastRun?.createdAt} />
                  </td>
                  <td className="num">{p.lastRun ? <Duration start={p.lastRun.startedAt} end={p.lastRun.finishedAt} /> : <span className="muted">-</span>}</td>
                </tr>
              ))}
            </Table>
            </div>
          )
        }
      </Panel>
      {adding && <NewPipeline project={project} onClose={() => setAdding(false)} />}
    </>
  );
}

function NewPipeline({ project, onClose }) {
  const conns = usePoll(async () => (await allPages(api, '/api/connections')).filter((c) => c.project === project && GIT_KINDS.includes(c.kind)), null, [project]);
  const [f, setF] = useState({ name: '', connection: '', repo: '', defaultBranch: 'main', yamlPath: 'pipeline.yml' });
  const act = useAction();
  const set = (k) => (e) => setF({ ...f, [k]: e.target.value });
  const connection = f.connection || conns.data?.[0]?.name || '';
  const submit = async () => {
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/pipelines`, { method: 'POST', body: { ...f, connection } }));
    if (res) navigate(projectPath(project, `/pipelines/${res.value.id}`));
  };
  return (
    <Dialog title="New pipeline" onClose={onClose} onSubmit={submit} submitLabel="Create pipeline" busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={f.name} onChange={set('name')} />
      </Field>
      <Field label="Connection" hint="A git connection of this project.">
        <select required value={connection} onChange={set('connection')}>
          {(conns.data ?? []).map((c) => (
            <option key={c.id}>{c.name}</option>
          ))}
        </select>
      </Field>
      {conns.data?.length === 0 && <p className="warn">This project has no git connection. Create one under Connections first.</p>}
      <Diagnostics error={conns.error} />
      <Field label="Repository" hint="The repository path under the connection, for example platform/orders-api.">
        <input required value={f.repo} onChange={set('repo')} />
      </Field>
      <Field label="Default branch">
        <input required value={f.defaultBranch} onChange={set('defaultBranch')} />
      </Field>
      <Field label="YAML path">
        <input required value={f.yamlPath} onChange={set('yamlPath')} />
      </Field>
    </Dialog>
  );
}

function ProjectRuns({ project, list, session }) {
  const [pipelineId, setPipelineId] = useState('');
  const [queueing, setQueueing] = useState(false);
  const pipelines = list.data ?? [];
  const picked = pipelines.find((p) => String(p.id) === pipelineId);
  const run = picked && session.can('runs.queue', project) && (
    <button type="button" className="primary" onClick={() => setQueueing(true)}>
      Run pipeline
    </button>
  );
  const bar = (
    <label className="inline-field">
      Pipeline
      <select value={pipelineId} onChange={(e) => setPipelineId(e.target.value)}>
        <option value="">All pipelines</option>
        {pipelines.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
    </label>
  );
  return (
    <>
      <RunHistory
        project={project}
        pipelineId={pipelineId}
        names={new Map(pipelines.map((p) => [p.id, p.name]))}
        actions={bar}
        emptyText={picked ? `No run of ${picked.name} yet.` : `No run in ${project} yet. Open a pipeline to run it.`}
        emptyAction={run}
      />
      {queueing && <QueueDialog project={project} pipeline={picked} onClose={() => setQueueing(false)} />}
    </>
  );
}

// RunHistory is the project's runs, or one pipeline's, newest first with Load more; names (pipeline
// id to name) adds the Pipeline column.
export function RunHistory({ project, pipelineId, names, title, actions, emptyText, emptyAction }) {
  const base = `/api/runs?project=${encodeURIComponent(project)}${pipelineId ? `&pipelineId=${pipelineId}` : ''}&limit=50`;
  const poll = usePoll(() => api(base), 15000, [base]);
  const [older, setOlder] = useState({ base, items: [], cursor: undefined });
  const more = useAction();
  const mine = older.base === base ? older : { items: [], cursor: undefined };
  const next = mine.cursor === undefined ? poll.data?.nextCursor : mine.cursor;
  const loadMore = () =>
    more.run(async () => {
      const page = await api(`${base}&cursor=${encodeURIComponent(next)}`);
      setOlder({ base, items: [...mine.items, ...page.items], cursor: page.nextCursor });
    });
  const runs = (d) => {
    const seen = new Set();
    return [...d.items, ...mine.items].filter((r) => !seen.has(r.id) && seen.add(r.id));
  };
  const head = ['Run', ...(names ? ['Pipeline'] : []), 'Reason', 'Started', { label: 'Duration', num: true }];
  return (
    <Panel title={title} actions={actions} poll={poll} empty={(d) => d.items.length === 0} emptyText={emptyText} emptyAction={emptyAction}>
      {(d) => (
        <>
          <div className="wide">
          <Table label={title ?? 'Runs'} head={head}>
            {runs(d).map((r) => (
              <tr key={r.id}>
                <td>
                  <RunRef run={r} />
                </td>
                {names && <td>{names.get(r.pipelineId) ?? <span className="muted">-</span>}</td>}
                <td>
                  {r.reason}
                  {r.requestedBy && <span className="muted"> by {r.requestedBy}</span>}
                </td>
                <td>
                  <Time iso={r.startedAt ?? r.createdAt} />
                </td>
                <td className="num">
                  <Duration start={r.startedAt} end={r.finishedAt} />
                </td>
              </tr>
            ))}
          </Table>
          </div>
          {next && (
            <div className="actions">
              <button type="button" onClick={loadMore} disabled={more.busy}>
                Load more
              </button>
            </div>
          )}
          <Diagnostics error={more.error} />
        </>
      )}
    </Panel>
  );
}
